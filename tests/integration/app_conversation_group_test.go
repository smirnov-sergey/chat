//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func testAppConversationGroup(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, firstCookie, secondCookie *http.Cookie) {
	t.Helper()
	request := func(method, path, body string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response, data := doAppRequest(t, client, req, status)
		if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
			t.Fatal("group response must disable caching and must not set a cookie")
		}
		if status == http.StatusNoContent {
			if len(data) != 0 {
				t.Fatal("204 response must have no body")
			}
		} else if response.Header.Get("Content-Type") != "application/json" {
			t.Fatal("response must be JSON")
		}
		return data
	}
	countGroups := func() int {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_group").Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	initialCount := countGroups()
	const body = `{"name":" Семья ","usernames":[" ANNA "]}`
	request("POST", "/conversations/group", body, nil, 401)
	for _, tt := range []struct {
		body   string
		status int
	}{
		{`{"name":" ","usernames":["anna"]}`, 400},
		{`{"name":"Team","usernames":[]}`, 400},
		{`{"name":"Team","usernames":["ivan"]}`, 400},
		{`{"name":"Team","usernames":["anna","ANNA"]}`, 400},
		{`{"name":"Team","usernames":["anna","missing"]}`, 404},
		{`{"name":"Team","usernames":["anna"],"owner_user_id":999}`, 400},
	} {
		request("POST", "/conversations/group", tt.body, firstCookie, tt.status)
	}
	if countGroups() != initialCount {
		t.Fatal("rejected requests must not create groups")
	}
	owner, err := repository.NewUserRepository(db).GetByUsername(ctx, "ivan")
	if err != nil {
		t.Fatal(err)
	}
	member, err := repository.NewUserRepository(db).GetByUsername(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	assertGroupAbsentFromList := func(groupID int64) {
		t.Helper()
		items := readAppConversationList(t, ctx, client, baseURL, secondCookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool {
			return item.ID == groupID
		})
		if index >= 0 {
			t.Fatalf("list = %+v, want group %d to be absent", items, groupID)
		}
	}
	assertPendingInvitations := func(cookie *http.Cookie, groupIDs ...int64) {
		t.Helper()
		var invitations []dto.ConversationGroupInvitationResponse
		if err := json.Unmarshal(request("GET", "/conversations/invitations", "", cookie, 200), &invitations); err != nil {
			t.Fatal(err)
		}
		if len(invitations) != len(groupIDs) {
			t.Fatalf("invitations = %+v, want groups %v", invitations, groupIDs)
		}
		for _, groupID := range groupIDs {
			if !slices.ContainsFunc(invitations, func(item dto.ConversationGroupInvitationResponse) bool { return item.ConversationID == groupID }) {
				t.Fatalf("missing invitation to group %d", groupID)
			}
		}
	}
	listEventsURL := baseURL + "/conversations/events"
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	var created [2]dto.ConversationGroupResponse
	for i := range created {
		data := request("POST", "/conversations/group?owner_user_id=999", body, firstCookie, 201)
		if err := json.Unmarshal(data, &created[i]); err != nil {
			t.Fatal(err)
		}
		if created[i].ID <= 0 || created[i].Type != conversation.TypeGroup || created[i].OwnerUserID != owner.ID || created[i].Name != "Семья" || created[i].CreatedAt.IsZero() {
			t.Fatalf("unexpected group: %+v", created[i])
		}
		assertGroupAbsentFromList(created[i].ID)
	}
	if created[0].ID == created[1].ID || countGroups() != initialCount+2 {
		t.Fatal("repeated creation must create distinct groups")
	}
	path := "/conversations/" + strconv.FormatInt(created[0].ID, 10)
	invitationPath := "/conversations/invitations/" + strconv.FormatInt(created[0].ID, 10)
	assertPendingInvitations(firstCookie)
	assertPendingInvitations(secondCookie, created[0].ID, created[1].ID)
	request("GET", path, "", firstCookie, 200)
	request("GET", path, "", secondCookie, 404)
	request("GET", path+"/messages", "", secondCookie, 404)
	ownerHistoryStream := openConversationEventStream(t, ctx, eventClient, baseURL+path+"/events", firstCookie)
	defer ownerHistoryStream.Close()
	ownerListStream := openConversationEventStream(t, ctx, eventClient, listEventsURL, firstCookie)
	defer ownerListStream.Close()
	listStream := openConversationEventStream(t, ctx, eventClient, listEventsURL, secondCookie)
	request("PATCH", invitationPath, `{"status":"accepted"}`, secondCookie, 204)
	assertEventFrame(t, ownerHistoryStream, messagesChangedFrame)
	assertEventFrame(t, ownerListStream, conversationsChangedFrame)
	assertEventFrame(t, listStream, conversationsChangedFrame)
	if err := ownerHistoryStream.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ownerListStream.Close(); err != nil {
		t.Fatal(err)
	}
	if err := listStream.Close(); err != nil {
		t.Fatal(err)
	}

	readInvitationJoin := func(cookie *http.Cookie) dto.ConversationMessageResponse {
		t.Helper()
		var page dto.ConversationMessagePageResponse
		data := request("GET", path+"/messages", "", cookie, 200)
		if err := json.Unmarshal(data, &page); err != nil || len(page.Messages) != 1 || page.NextCursor != nil {
			t.Fatalf("history after accepting invitation = (%s, %v), want one join record", data, err)
		}
		record := page.Messages[0]
		if record.ID <= 0 || record.CreatedAt.IsZero() || record.ConversationID != created[0].ID ||
			record.Kind != conversation.MessageKindJoinedByInvitation || record.SenderUserID != member.ID || record.SenderUsername != member.Username ||
			record.Text != "anna вступил(а) в группу по персональному приглашению" {
			t.Fatalf("unexpected invitation join record: %+v", record)
		}
		items := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == created[0].ID })
		preview := record
		preview.SenderUsername = ""
		if index < 0 || items[index].LastMessage == nil || *items[index].LastMessage != preview {
			t.Fatalf("list = %+v, want group %d with last_message %+v", items, created[0].ID, preview)
		}
		return record
	}
	invitationJoin := readInvitationJoin(firstCookie)
	if record := readInvitationJoin(secondCookie); record != invitationJoin {
		t.Fatalf("new member's join record = %+v, want %+v", record, invitationJoin)
	}
	request("PATCH", invitationPath, `{"status":"accepted"}`, secondCookie, 204)
	for _, cookie := range []*http.Cookie{firstCookie, secondCookie} {
		if record := readInvitationJoin(cookie); record != invitationJoin {
			t.Fatalf("join record after accepting again = %+v, want %+v", record, invitationJoin)
		}
	}

	assertPendingInvitations(secondCookie, created[1].ID)
	for _, cookie := range []*http.Cookie{firstCookie, secondCookie} {
		var read dto.ConversationResponse
		if err := json.Unmarshal(request("GET", path, "", cookie, 200), &read); err != nil {
			t.Fatal(err)
		}
		if read.ID != created[0].ID || read.Type != conversation.TypeGroup {
			t.Fatalf("unexpected conversation: %+v", read)
		}
		var list []dto.ConversationListItemResponse
		if err := json.Unmarshal(request("GET", "/conversations", "", cookie, 200), &list); err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, c := range list {
			if c.ID == created[0].ID || c.ID == created[1].ID {
				if c.Title != "Семья" {
					t.Fatalf("unexpected group title: %q", c.Title)
				}
				found++
			}
			if c.Type == conversation.TypePersonal && c.Title != "Избранное" {
				t.Fatalf("unexpected personal title: %q", c.Title)
			}
		}
		wantGroups := 1
		if cookie == firstCookie {
			wantGroups = 2
		}
		if found != wantGroups {
			t.Fatalf("group count in the list = %d, want %d", found, wantGroups)
		}
		request("POST", path+"/messages", appMessageBody(t, "Привет группе!"), cookie, 201)
	}
	var history dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request("GET", path+"/messages", "", secondCookie, 200), &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 3 || history.NextCursor != nil {
		t.Fatalf("unexpected group history: %+v", history)
	}
	for _, message := range history.Messages[:2] {
		if message.ConversationID != created[0].ID || message.Text != "Привет группе!" {
			t.Fatalf("unexpected group message: %+v", message)
		}
	}
	if history.Messages[0].SenderUserID != member.ID || history.Messages[0].SenderUsername != member.Username ||
		history.Messages[1].SenderUserID != owner.ID || history.Messages[1].SenderUsername != owner.Username {
		t.Fatalf("unexpected authors in group history: %+v", history.Messages[:2])
	}
	if history.Messages[2] != invitationJoin {
		t.Fatalf("history contains invitation join record %+v, want %+v", history.Messages[2], invitationJoin)
	}
	var newer dto.ConversationMessagePageResponse
	afterPath := path + "/messages?after_id=" + strconv.FormatInt(invitationJoin.ID, 10)
	if err := json.Unmarshal(request("GET", afterPath, "", secondCookie, 200), &newer); err != nil {
		t.Fatal(err)
	}
	if newer.NextCursor != nil || !slices.Equal(newer.Messages, []dto.ConversationMessageResponse{history.Messages[1], history.Messages[0]}) {
		t.Fatalf("history after the join record = %+v, want both messages with their authors in ascending order", newer)
	}
	request(http.MethodPut, path+"/messages/read-marker",
		`{"message_id":`+strconv.FormatInt(history.Messages[1].ID, 10)+`}`, secondCookie, http.StatusNoContent)
	for _, cookie := range []*http.Cookie{firstCookie, secondCookie} {
		items := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == created[0].ID })
		if index < 0 || items[index].PeerLastReadMessageID != nil {
			t.Fatalf("group list = %+v, want group without a peer marker", items)
		}
	}
	ownerPath := path + "/members/" + strconv.FormatInt(owner.ID, 10)
	memberPath := path + "/members/" + strconv.FormatInt(member.ID, 10)
	eventsURL := baseURL + path + "/events"
	assertMemberRemovalEvents := func(actorCookie *http.Cookie) {
		t.Helper()
		memberHistory := openConversationEventStream(t, ctx, eventClient, eventsURL, secondCookie)
		defer memberHistory.Close()
		ownerHistory := openConversationEventStream(t, ctx, eventClient, eventsURL, firstCookie)
		defer ownerHistory.Close()
		ownerList := openConversationEventStream(t, ctx, eventClient, listEventsURL, firstCookie)
		defer ownerList.Close()
		memberList := openConversationEventStream(t, ctx, eventClient, listEventsURL, secondCookie)
		defer memberList.Close()

		request("DELETE", memberPath, "", actorCookie, 204)
		if rest, err := io.ReadAll(memberHistory); err != nil || len(rest) != 0 {
			t.Fatalf("stream did not end after membership removal: data = %q, error = %v", rest, err)
		}
		assertEventFrame(t, ownerHistory, messagesChangedFrame)
		assertEventFrame(t, ownerList, conversationsChangedFrame)
		assertEventFrame(t, memberList, conversationsChangedFrame)
	}
	request("DELETE", ownerPath, "", firstCookie, 409)
	request("DELETE", ownerPath, "", secondCookie, 403)
	assertMemberRemovalEvents(secondCookie)

	readOwnerHistory := func() dto.ConversationMessagePageResponse {
		t.Helper()
		var page dto.ConversationMessagePageResponse
		data := request("GET", path+"/messages", "", firstCookie, 200)
		if err := json.Unmarshal(data, &page); err != nil || page.NextCursor != nil {
			t.Fatalf("owner history = (%s, %v), want a single page", data, err)
		}
		return page
	}
	assertLastMessage := func(want dto.ConversationMessageResponse) {
		t.Helper()
		want.SenderUsername = ""
		items := readAppConversationList(t, ctx, client, baseURL, firstCookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == created[0].ID })
		if index < 0 || items[index].LastMessage == nil || *items[index].LastMessage != want {
			t.Fatalf("list = %+v, want group %d with last_message %+v", items, created[0].ID, want)
		}
	}

	historyAfterLeave := readOwnerHistory()
	if len(historyAfterLeave.Messages) != len(history.Messages)+1 || !slices.Equal(historyAfterLeave.Messages[1:], history.Messages) {
		t.Fatalf("history after leaving = %+v, want the leave record followed by existing messages", historyAfterLeave)
	}
	leaveRecord := historyAfterLeave.Messages[0]
	if leaveRecord.ID <= 0 || leaveRecord.ConversationID != created[0].ID || leaveRecord.CreatedAt.IsZero() ||
		leaveRecord.Kind != conversation.MessageKindLeftGroup || leaveRecord.SenderUserID != member.ID ||
		leaveRecord.Text != "anna вышел(а) из группы" {
		t.Fatalf("unexpected leave record: %+v", leaveRecord)
	}
	assertLastMessage(leaveRecord)

	request("DELETE", memberPath, "", secondCookie, 404)
	if page := readOwnerHistory(); !slices.Equal(page.Messages, historyAfterLeave.Messages) {
		t.Fatalf("history after leaving again = %+v, want unchanged history %+v", page, historyAfterLeave)
	}
	assertLastMessage(leaveRecord)

	assertMemberAccessRevoked := func() {
		t.Helper()
		request("GET", path, "", secondCookie, 404)
		request("POST", path+"/messages", appMessageBody(t, "Нет доступа"), secondCookie, 404)
		request("GET", path+"/messages", "", secondCookie, 404)
		request("GET", path+"/events", "", secondCookie, 404)

		var list []dto.ConversationListItemResponse
		if err := json.Unmarshal(request("GET", "/conversations", "", secondCookie, 200), &list); err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.ID == created[0].ID {
				t.Fatal("group must disappear from the former member's list")
			}
		}
	}
	assertMemberAccessRevoked()
	request("GET", path, "", firstCookie, 200)

	invitationsPath := path + "/invitations?user_id=999"
	request("POST", invitationsPath, `{"usernames":["anna"]}`, nil, 401)
	request("POST", invitationsPath, `{"usernames":["anna"]}`, secondCookie, 404)
	request("POST", invitationsPath, `{"usernames":[]}`, firstCookie, 400)
	request("POST", invitationsPath, `{"usernames":["anna","missing"]}`, firstCookie, 404)
	request("GET", path, "", secondCookie, 404)
	for range 2 {
		request("POST", invitationsPath, `{"usernames":[" ANNA ","anna","ivan"]}`, firstCookie, 204)
	}
	request("GET", path, "", secondCookie, 404)
	assertGroupAbsentFromList(created[0].ID)
	assertPendingInvitations(secondCookie, created[1].ID)
	testAppGroupInvite(t, ctx, client, baseURL, created[0], firstCookie, secondCookie)
	var memberCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_members WHERE conversation_id = $1", created[0].ID).Scan(&memberCount); err != nil {
		t.Fatal(err)
	}
	if memberCount != 2 {
		t.Fatalf("member count = %d, want 2", memberCount)
	}
	request("POST", invitationsPath, `{"usernames":["ivan"]}`, secondCookie, 403)
	request("GET", path, "", secondCookie, 200)
	var restoredHistory dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request("GET", path+"/messages", "", secondCookie, 200), &restoredHistory); err != nil {
		t.Fatal(err)
	}
	if len(restoredHistory.Messages) != len(historyAfterLeave.Messages)+1 ||
		!slices.Equal(restoredHistory.Messages[1:], historyAfterLeave.Messages) {
		t.Fatalf("history after joining = %+v, want the join record followed by existing messages", restoredHistory)
	}
	joinRecord := restoredHistory.Messages[0]
	if joinRecord.Kind != conversation.MessageKindJoinedByLink || joinRecord.SenderUserID != member.ID ||
		joinRecord.Text != "anna вступил(а) в группу по ссылке-приглашению" {
		t.Fatalf("unexpected join record: %+v", joinRecord)
	}
	request("POST", path+"/messages", appMessageBody(t, "Снова в группе"), secondCookie, 201)
	assertMemberRemovalEvents(firstCookie)
	assertMemberAccessRevoked()

	ownerHistory := readOwnerHistory()
	if len(ownerHistory.Messages) != 2+len(restoredHistory.Messages) || ownerHistory.Messages[1].SenderUserID != member.ID ||
		ownerHistory.Messages[1].Text != "Снова в группе" || !slices.Equal(ownerHistory.Messages[2:], restoredHistory.Messages) {
		t.Fatalf("former member's messages must remain available: %+v", ownerHistory)
	}
	removalRecord := ownerHistory.Messages[0]
	if removalRecord.ID <= 0 || removalRecord.ConversationID != created[0].ID || removalRecord.CreatedAt.IsZero() ||
		removalRecord.Kind != conversation.MessageKindRemovedFromGroup || removalRecord.SenderUserID != owner.ID ||
		removalRecord.Text != "ivan исключил(а) anna из группы" {
		t.Fatalf("unexpected member removal record: %+v", removalRecord)
	}
	assertLastMessage(removalRecord)

	request("DELETE", memberPath, "", firstCookie, 404)
	if page := readOwnerHistory(); !slices.Equal(page.Messages, ownerHistory.Messages) {
		t.Fatalf("history after removing again = %+v, want unchanged history %+v", page, ownerHistory)
	}
	assertLastMessage(removalRecord)

	var personal dto.ConversationResponse
	data := request("POST", "/conversations/personal", "", firstCookie, 200)
	if err := json.Unmarshal(data, &personal); err != nil || personal.ID <= 0 {
		t.Fatalf("personal conversation for group-only route checks = (%s, %v)", data, err)
	}
	var direct dto.ConversationResponse
	data = request("POST", "/conversations/direct", `{"recipient_username":"anna"}`, firstCookie, 200)
	if err := json.Unmarshal(data, &direct); err != nil || direct.ID <= 0 {
		t.Fatalf("direct conversation for group-only route checks = (%s, %v)", data, err)
	}
	for _, id := range []int64{personal.ID, direct.ID, 9223372036854775807} {
		nonGroupPath := "/conversations/" + strconv.FormatInt(id, 10)
		request("POST", nonGroupPath+"/invitations", `{"usernames":["anna"]}`, firstCookie, 404)
		request("DELETE", nonGroupPath+"/members/"+strconv.FormatInt(owner.ID, 10), "", firstCookie, 404)
	}

	emptyGroupID := created[1].ID
	emptyGroupPath := "/conversations/" + strconv.FormatInt(emptyGroupID, 10)
	emptyGroupMemberPath := emptyGroupPath + "/members/" + strconv.FormatInt(member.ID, 10)
	emptyGroupInvitationPath := "/conversations/invitations/" + strconv.FormatInt(emptyGroupID, 10)
	listStream = openConversationEventStream(t, ctx, eventClient, listEventsURL, secondCookie)
	request("POST", emptyGroupPath+"/invitations", `{"usernames":["anna"]}`, firstCookie, 204)
	request("PATCH", emptyGroupInvitationPath, `{"status":"accepted"}`, firstCookie, 404)
	assertPendingInvitations(secondCookie, emptyGroupID)
	assertGroupAbsentFromList(emptyGroupID)
	var link dto.ConversationGroupInviteResponse
	if err := json.Unmarshal(request("POST", emptyGroupPath+"/invite", "", firstCookie, 200), &link); err != nil || link.Token == "" {
		t.Fatalf("issue must return a token, decode error = %v", err)
	}
	joinBody, err := json.Marshal(dto.ConversationJoinRequest{Token: link.Token})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/conversations/join", string(joinBody), secondCookie, 200)
	assertEventFrame(t, listStream, conversationsChangedFrame)
	items := readAppConversationList(t, ctx, client, baseURL, secondCookie)
	index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == emptyGroupID })
	if index < 0 || items[index].LastMessage == nil || items[index].LastMessage.Kind != conversation.MessageKindJoinedByLink {
		t.Fatalf("list = %+v, want the joined group with a join record", items)
	}
	assertPendingInvitations(secondCookie)
	request("PATCH", emptyGroupInvitationPath, `{"status":"accepted"}`, secondCookie, 204)
	request("DELETE", emptyGroupMemberPath, "", firstCookie, 204)
	assertEventFrame(t, listStream, conversationsChangedFrame)
	assertGroupAbsentFromList(emptyGroupID)
	if err := listStream.Close(); err != nil {
		t.Fatal(err)
	}

	var declinedGroup dto.ConversationGroupResponse
	if err := json.Unmarshal(request("POST", "/conversations/group", `{"name":"Друзья","usernames":["anna"]}`, firstCookie, 201), &declinedGroup); err != nil {
		t.Fatal(err)
	}
	declinedGroupID := strconv.FormatInt(declinedGroup.ID, 10)
	declinedGroupPath := "/conversations/" + declinedGroupID
	declinedInvitationPath := "/conversations/invitations/" + declinedGroupID
	assertPendingInvitations(secondCookie, declinedGroup.ID)
	for range 2 {
		request("PATCH", declinedInvitationPath, `{"status":"declined"}`, secondCookie, 204)
	}
	request("PATCH", declinedInvitationPath, `{"status":"accepted"}`, secondCookie, 409)
	request("POST", declinedGroupPath+"/invitations", `{"usernames":["anna"]}`, firstCookie, 204)
	assertPendingInvitations(secondCookie)
	request("GET", declinedGroupPath, "", secondCookie, 404)
	request("GET", declinedGroupPath+"/messages", "", secondCookie, 404)
	assertGroupAbsentFromList(declinedGroup.ID)

	previous := history.Messages[0]
	for _, tt := range []struct {
		query string
		want  []dto.ConversationMessageResponse
	}{
		{"", ownerHistory.Messages},
		{"?after_id=" + strconv.FormatInt(previous.ID, 10), []dto.ConversationMessageResponse{leaveRecord, joinRecord, ownerHistory.Messages[1], removalRecord}},
		{"?before_id=" + strconv.FormatInt(joinRecord.ID, 10), historyAfterLeave.Messages},
	} {
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(request("GET", path+"/messages"+tt.query, "", firstCookie, 200), &page); err != nil {
			t.Fatal(err)
		}
		if page.NextCursor != nil || !slices.Equal(page.Messages, tt.want) {
			t.Fatalf("history %q = %+v, want %+v", tt.query, page, tt.want)
		}
	}
}
