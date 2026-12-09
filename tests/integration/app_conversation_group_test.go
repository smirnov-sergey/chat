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
	assertEmptyGroupInList := func(groupID int64, wantPresent bool) {
		t.Helper()
		items := readAppConversationList(t, ctx, client, baseURL, secondCookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool {
			return item.ID == groupID
		})
		if (index >= 0) != wantPresent {
			t.Fatalf("list = %+v, want group %d present: %t", items, groupID, wantPresent)
		}
		if index >= 0 && items[index].LastMessage != nil {
			t.Fatal("the empty group must have no last message")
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
		assertEmptyGroupInList(created[i].ID, false)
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
	listStream := openConversationEventStream(t, ctx, eventClient, listEventsURL, secondCookie)
	request("PATCH", invitationPath, `{"status":"accepted"}`, secondCookie, 204)
	assertEventFrame(t, listStream, conversationsChangedFrame)
	assertEmptyGroupInList(created[0].ID, true)
	if err := listStream.Close(); err != nil {
		t.Fatal(err)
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
		request("POST", path+"/messages", `{"text":"Привет группе!"}`, cookie, 201)
	}
	var history dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request("GET", path+"/messages", "", secondCookie, 200), &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 2 || history.NextCursor != nil {
		t.Fatalf("unexpected group history: %+v", history)
	}
	for _, message := range history.Messages {
		if message.ConversationID != created[0].ID || message.Text != "Привет группе!" {
			t.Fatalf("unexpected group message: %+v", message)
		}
	}
	if history.Messages[0].SenderUserID == history.Messages[1].SenderUserID {
		t.Fatal("history must include messages from both participants")
	}
	member, err := repository.NewUserRepository(db).GetByUsername(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	ownerPath := path + "/members/" + strconv.FormatInt(owner.ID, 10)
	memberPath := path + "/members/" + strconv.FormatInt(member.ID, 10)
	eventsURL := baseURL + path + "/events"
	assertStreamClosed := func(stream io.Reader) {
		t.Helper()
		if rest, err := io.ReadAll(stream); err != nil || len(rest) != 0 {
			t.Fatalf("stream did not end after membership removal: data = %q, error = %v", rest, err)
		}
	}
	request("DELETE", ownerPath, "", firstCookie, 409)
	request("DELETE", ownerPath, "", secondCookie, 403)
	stream := openConversationEventStream(t, ctx, client, eventsURL, secondCookie)
	request("DELETE", memberPath, "", secondCookie, 204)
	assertStreamClosed(stream)
	request("DELETE", memberPath, "", secondCookie, 404)

	assertMemberAccessRevoked := func() {
		t.Helper()
		request("GET", path, "", secondCookie, 404)
		request("POST", path+"/messages", `{"text":"Нет доступа"}`, secondCookie, 404)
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
	assertEmptyGroupInList(created[0].ID, false)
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
	if len(restoredHistory.Messages) != len(history.Messages) {
		t.Fatal("joining must grant access to existing history")
	}
	for i := range history.Messages {
		if restoredHistory.Messages[i].ID != history.Messages[i].ID {
			t.Fatal("existing history must remain unchanged")
		}
	}
	request("POST", path+"/messages", `{"text":"Снова в группе"}`, secondCookie, 201)
	stream = openConversationEventStream(t, ctx, client, eventsURL, secondCookie)
	request("DELETE", memberPath, "", firstCookie, 204)
	assertStreamClosed(stream)
	request("DELETE", memberPath, "", firstCookie, 404)
	assertMemberAccessRevoked()

	var ownerHistory dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request("GET", path+"/messages", "", firstCookie, 200), &ownerHistory); err != nil {
		t.Fatal(err)
	}
	if len(ownerHistory.Messages) != 3 || ownerHistory.Messages[0].SenderUserID != member.ID || ownerHistory.Messages[0].Text != "Снова в группе" {
		t.Fatalf("former member's messages must remain available: %+v", ownerHistory)
	}
	personal, err := repository.NewConversationRepository(db).GetPersonalByUser(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationRepository(db).GetDirectByUsers(ctx, owner.ID, member.ID)
	if err != nil {
		t.Fatal(err)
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
	assertEmptyGroupInList(emptyGroupID, false)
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
	assertEmptyGroupInList(emptyGroupID, true)
	assertPendingInvitations(secondCookie)
	request("PATCH", emptyGroupInvitationPath, `{"status":"accepted"}`, secondCookie, 204)
	request("DELETE", emptyGroupMemberPath, "", firstCookie, 204)
	assertEventFrame(t, listStream, conversationsChangedFrame)
	assertEmptyGroupInList(emptyGroupID, false)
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
	assertEmptyGroupInList(declinedGroup.ID, false)

	// Seed a system record to exercise the read paths independently of joining by link.
	previous := ownerHistory.Messages[0]
	record := dto.ConversationMessageResponse{
		ConversationID: created[0].ID,
		SenderUserID:   member.ID,
		Kind:           conversation.MessageKindJoinedByLink,
		Text:           "anna вступил(а) в группу по ссылке-приглашению",
		CreatedAt:      time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := db.QueryRowContext(ctx, `
			INSERT INTO conversations_messages (conversation_id, sender_user_id, kind, text, created_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		record.ConversationID, record.SenderUserID, record.Kind, record.Text, record.CreatedAt).Scan(&record.ID); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		query string
		want  []dto.ConversationMessageResponse
	}{
		{"", append([]dto.ConversationMessageResponse{record}, ownerHistory.Messages...)},
		{"?after_id=" + strconv.FormatInt(previous.ID, 10), []dto.ConversationMessageResponse{record}},
		{"?before_id=" + strconv.FormatInt(record.ID, 10), ownerHistory.Messages},
	} {
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(request("GET", path+"/messages"+tt.query, "", firstCookie, 200), &page); err != nil {
			t.Fatal(err)
		}
		if page.NextCursor != nil || !slices.Equal(page.Messages, tt.want) {
			t.Fatalf("history %q = %+v, want %+v", tt.query, page, tt.want)
		}
	}

	items := readAppConversationList(t, ctx, client, baseURL, firstCookie)
	index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == record.ConversationID })
	if index < 0 || items[index].LastMessage == nil || *items[index].LastMessage != record {
		t.Fatalf("list = %+v, want last_message %+v", items, record)
	}
}
