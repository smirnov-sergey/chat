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

	oldToken := issue()
	activeToken := issue()
	if oldToken == activeToken {
		t.Fatal("issuing a new invite must replace the token")
	}
	join(activeToken, nil, http.StatusUnauthorized)
	join(oldToken, inviteeCookie, http.StatusNotFound)
	request(http.MethodGet, groupPath, "", inviteeCookie, http.StatusNotFound)

	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	stream := openConversationEventStream(t, ctx, eventClient, baseURL+"/conversations/events", inviteeCookie)
	defer stream.Close()
	assertJoined(activeToken)
	assertEventFrame(t, stream, conversationsChangedFrame)
	list := readAppConversationList(t, ctx, client, baseURL, inviteeCookie)
	if !slices.ContainsFunc(list, func(item dto.ConversationListItemResponse) bool { return item.ID == group.ID }) {
		t.Fatal("the group must appear in the invitee's list after joining")
	}

	var history dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request(http.MethodGet, groupPath+"/messages", "", inviteeCookie, http.StatusOK), &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) == 0 || history.Messages[0].ConversationID != group.ID {
		t.Fatal("the invitee must see the group's existing history")
	}
	request(http.MethodPost, invitePath, "", inviteeCookie, http.StatusForbidden)
	request(http.MethodDelete, invitePath, "", inviteeCookie, http.StatusForbidden)
	assertJoined(activeToken)

	request(http.MethodDelete, invitePath, "", ownerCookie, http.StatusNoContent)
	join(activeToken, inviteeCookie, http.StatusNotFound)
	request(http.MethodGet, groupPath, "", inviteeCookie, http.StatusOK)
}
