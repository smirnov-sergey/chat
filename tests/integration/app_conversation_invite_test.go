//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
)

func testAppGroupInvite(t *testing.T, ctx context.Context, client *http.Client, baseURL string, group dto.ConversationGroupResponse, ownerCookie, inviteeCookie *http.Cookie) {
	t.Helper()
	groupPath := "/conversations/" + strconv.FormatInt(group.ID, 10)
	invitePath := groupPath + "/invite"

	request := func(method, path, body string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		_, data := doAppRequest(t, client, req, status)
		return data
	}

	issue := func() string {
		t.Helper()
		var invite dto.ConversationGroupInviteResponse
		data := request(http.MethodPost, invitePath, "", ownerCookie, http.StatusOK)
		if err := json.Unmarshal(data, &invite); err != nil || invite.Token == "" {
			t.Fatalf("issue must return a token, decode error = %v", err)
		}
		return invite.Token
	}
	join := func(token string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		body, err := json.Marshal(dto.ConversationJoinRequest{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		return request(http.MethodPost, "/conversations/join", string(body), cookie, status)
	}
	assertJoined := func(token string) {
		t.Helper()
		var got dto.ConversationGroupResponse
		if err := json.Unmarshal(join(token, inviteeCookie, http.StatusOK), &got); err != nil {
			t.Fatal(err)
		}
		if got.ID != group.ID || got.Type != group.Type || got.OwnerUserID != group.OwnerUserID ||
			got.Name != group.Name || !got.CreatedAt.Equal(group.CreatedAt) {
			t.Fatalf("join returned group %+v, want %+v", got, group)
		}
	}
	readHistory := func(cookie *http.Cookie, query string) dto.ConversationMessagePageResponse {
		t.Helper()
		var page dto.ConversationMessagePageResponse
		data := request(http.MethodGet, groupPath+"/messages"+query, "", cookie, http.StatusOK)
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatal(err)
		}
		return page
	}

	oldToken := issue()
	activeToken := issue()
	if oldToken == activeToken {
		t.Fatal("issuing a new invite must replace the token")
	}
	join(activeToken, nil, http.StatusUnauthorized)
	join(oldToken, inviteeCookie, http.StatusNotFound)
	request(http.MethodGet, groupPath, "", inviteeCookie, http.StatusNotFound)

	before := readHistory(ownerCookie, "")
	if len(before.Messages) == 0 {
		t.Fatal("expected history before joining")
	}
	after := "?after_id=" + strconv.FormatInt(before.Messages[0].ID, 10)
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	ownerHistoryStream := openConversationEventStream(t, ctx, eventClient, baseURL+groupPath+"/events", ownerCookie)
	defer ownerHistoryStream.Close()
	ownerListStream := openConversationEventStream(t, ctx, eventClient, baseURL+"/conversations/events", ownerCookie)
	defer ownerListStream.Close()
	inviteeListStream := openConversationEventStream(t, ctx, eventClient, baseURL+"/conversations/events", inviteeCookie)
	defer inviteeListStream.Close()

	assertJoined(activeToken)
	assertEventFrame(t, ownerHistoryStream, messagesChangedFrame)
	page := readHistory(ownerCookie, after)
	if len(page.Messages) != 1 || page.NextCursor != nil || page.Messages[0].ConversationID != group.ID ||
		page.Messages[0].Kind != conversation.MessageKindJoinedByLink {
		t.Fatalf("history after joining = %+v, want one join record", page)
	}
	record := page.Messages[0]

	assertEventFrame(t, ownerListStream, conversationsChangedFrame)
	assertEventFrame(t, inviteeListStream, conversationsChangedFrame)
	preview := record
	preview.SenderUsername = ""
	for _, cookie := range []*http.Cookie{ownerCookie, inviteeCookie} {
		list := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(list, func(item dto.ConversationListItemResponse) bool { return item.ID == group.ID })
		if index < 0 || list[index].LastMessage == nil || *list[index].LastMessage != preview {
			t.Fatalf("list = %+v, want group %d with last_message %+v", list, group.ID, preview)
		}
	}
	inviteeHistory := readHistory(inviteeCookie, "")
	wantHistory := append([]dto.ConversationMessageResponse{record}, before.Messages...)
	if !slices.Equal(inviteeHistory.Messages, wantHistory) {
		t.Fatalf("invitee history = %+v, want %+v", inviteeHistory, wantHistory)
	}
	request(http.MethodPost, invitePath, "", inviteeCookie, http.StatusForbidden)
	request(http.MethodDelete, invitePath, "", inviteeCookie, http.StatusForbidden)
	assertJoined(activeToken)
	if page := readHistory(ownerCookie, after); len(page.Messages) != 1 || page.Messages[0] != record || page.NextCursor != nil {
		t.Fatalf("history after repeated join = %+v, want the same join record", page)
	}

	request(http.MethodDelete, invitePath, "", ownerCookie, http.StatusNoContent)
	join(activeToken, inviteeCookie, http.StatusNotFound)
	request(http.MethodGet, groupPath, "", inviteeCookie, http.StatusOK)
}
