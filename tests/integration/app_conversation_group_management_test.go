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

func testAppConversationGroupManagement(t *testing.T, ctx context.Context, client *http.Client, baseURL string, ownerCookie, memberCookie *http.Cookie) {
	t.Helper()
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

	const initialName = "Проект"
	var group dto.ConversationGroupResponse
	data := request(http.MethodPost, "/conversations/group", `{"name":"Проект","usernames":["anna"]}`, ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &group); err != nil || group.ID <= 0 || group.OwnerUserID <= 0 || group.Name != initialName {
		t.Fatalf("created group = (%+v, %v)", group, err)
	}
	var member dto.UserResponse
	data = request(http.MethodGet, "/users/me", "", memberCookie, http.StatusOK)
	if err := json.Unmarshal(data, &member); err != nil || member.ID <= 0 || member.ID == group.OwnerUserID {
		t.Fatalf("member profile = (%+v, %v)", member, err)
	}

	id := strconv.FormatInt(group.ID, 10)
	conversationPath := "/conversations/" + id
	detailsPath := conversationPath + "/group"
	membersPath := detailsPath + "/members"
	namePath := detailsPath + "/name"
	ownerPath := detailsPath + "/owner"
	transferBody := `{"user_id":` + strconv.FormatInt(member.ID, 10) + `}`
	leavePath := conversationPath + "/members/" + strconv.FormatInt(group.OwnerUserID, 10)
	assertGroup := func(data []byte, ownerID int64, name string) {
		t.Helper()
		var got dto.ConversationGroupResponse
		if err := json.Unmarshal(data, &got); err != nil || got.ConversationResponse != group.ConversationResponse ||
			got.OwnerUserID != ownerID || got.Name != name {
			t.Fatalf("group response = (%+v, %v), want group %d, owner %d, name %q", got, err, group.ID, ownerID, name)
		}
	}
	assertTitle := func(cookie *http.Cookie, want string) {
		t.Helper()
		list := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(list, func(item dto.ConversationListItemResponse) bool { return item.ID == group.ID })
		if want == "" {
			if index >= 0 {
				t.Fatalf("group %d must be absent from list %+v", group.ID, list)
			}
			return
		}
		if index < 0 || list[index].Title != want {
			t.Fatalf("list = %+v, want group %d with title %q", list, group.ID, want)
		}
	}
	readOwnershipNotifications := func(cookie *http.Cookie) []dto.NotificationResponse {
		t.Helper()
		data := request(http.MethodGet, "/notifications", "", cookie, http.StatusOK)
		var page dto.NotificationPageResponse
		if err := json.Unmarshal(data, &page); err != nil || page.Notifications == nil {
			t.Fatalf("notification list = %s, error = %v, want a page", data, err)
		}
		var transfers []dto.NotificationResponse
		for _, item := range page.Notifications {
			if item.ConversationID == group.ID && item.Kind == "group_transfer_ownership" {
				transfers = append(transfers, item)
			}
		}
		return transfers
	}
	readMembers := func(cookie *http.Cookie) []dto.ConversationGroupMemberResponse {
		t.Helper()
		data := request(http.MethodGet, membersPath, "", cookie, http.StatusOK)
		var members []dto.ConversationGroupMemberResponse
		if err := json.Unmarshal(data, &members); err != nil {
			t.Fatalf("group members = %s, error = %v", data, err)
		}
		return members
	}

	request(http.MethodGet, detailsPath, "", memberCookie, http.StatusNotFound)
	request(http.MethodGet, membersPath, "", nil, http.StatusUnauthorized)
	request(http.MethodGet, membersPath, "", memberCookie, http.StatusNotFound)
	if members := readMembers(ownerCookie); len(members) != 1 || members[0].UserID != group.OwnerUserID {
		t.Fatalf("group members before acceptance = %+v, want only the owner", members)
	}
	request(http.MethodPut, ownerPath, transferBody, ownerCookie, http.StatusNotFound)
	request(http.MethodPatch, "/conversations/invitations/"+id, `{"status":"accepted"}`, memberCookie, http.StatusNoContent)
	request(http.MethodGet, membersPath, "", memberCookie, http.StatusNotFound)
	if members := readMembers(ownerCookie); len(members) != 2 || !slices.Contains(members, dto.ConversationGroupMemberResponse{
		UserID: member.ID, Username: member.Username,
	}) {
		t.Fatalf("group members after acceptance = %+v, want owner and %s", members, member.Username)
	}
	assertGroup(request(http.MethodGet, detailsPath, "", memberCookie, http.StatusOK), group.OwnerUserID, initialName)
	assertTitle(ownerCookie, initialName)
	assertTitle(memberCookie, initialName)

	const newName = "Команда"
	const renameBody = `{"name":" Команда "}`
	request(http.MethodPatch, namePath, renameBody, memberCookie, http.StatusForbidden)
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	eventsURL := baseURL + "/conversations/events"
	ownerStream := openConversationEventStream(t, ctx, eventClient, eventsURL, ownerCookie)
	memberStream := openConversationEventStream(t, ctx, eventClient, eventsURL, memberCookie)
	assertGroup(request(http.MethodPatch, namePath, renameBody, ownerCookie, http.StatusOK), group.OwnerUserID, newName)
	assertEventFrame(t, ownerStream, conversationsChangedFrame)
	assertEventFrame(t, memberStream, conversationsChangedFrame)
	assertTitle(ownerCookie, newName)
	assertTitle(memberCookie, newName)

	request(http.MethodPut, ownerPath, transferBody, memberCookie, http.StatusForbidden)
	request(http.MethodDelete, leavePath, "", ownerCookie, http.StatusConflict)
	if items := readOwnershipNotifications(memberCookie); len(items) != 0 {
		t.Fatalf("ownership notifications before transfer = %+v, want none", items)
	}
	assertGroup(request(http.MethodPut, ownerPath, transferBody, ownerCookie, http.StatusOK), member.ID, newName)
	request(http.MethodGet, membersPath, "", ownerCookie, http.StatusNotFound)
	items := readOwnershipNotifications(memberCookie)
	if len(items) != 1 || items[0].ID <= 0 || items[0].ReadAt != nil || items[0].CreatedAt.IsZero() {
		t.Fatalf("new owner's notifications = %+v, want one unread ownership transfer", items)
	}
	if items := readOwnershipNotifications(ownerCookie); len(items) != 0 {
		t.Fatalf("former owner's transfer notifications = %+v, want none", items)
	}
	assertGroup(request(http.MethodPut, ownerPath, transferBody, memberCookie, http.StatusOK), member.ID, newName)
	if after := readOwnershipNotifications(memberCookie); len(after) != 1 || after[0].ID != items[0].ID {
		t.Fatalf("notifications after transfer to self = %+v, want only notification %d", after, items[0].ID)
	}
	assertGroup(request(http.MethodGet, detailsPath, "", ownerCookie, http.StatusOK), member.ID, newName)
	request(http.MethodPatch, namePath, `{"name":"Прежний владелец"}`, ownerCookie, http.StatusForbidden)
	const finalName = "Новая команда"
	assertGroup(request(http.MethodPatch, namePath, `{"name":"Новая команда"}`, memberCookie, http.StatusOK), member.ID, finalName)
	request(http.MethodDelete, conversationPath+"/members/"+strconv.FormatInt(member.ID, 10), "", memberCookie, http.StatusConflict)

	request(http.MethodDelete, leavePath, "", ownerCookie, http.StatusNoContent)
	if members := readMembers(memberCookie); len(members) != 1 || members[0].UserID != member.ID {
		t.Fatalf("group members after departure = %+v, want only the new owner", members)
	}
	request(http.MethodGet, detailsPath, "", ownerCookie, http.StatusNotFound)
	assertTitle(ownerCookie, "")
	assertGroup(request(http.MethodGet, detailsPath, "", memberCookie, http.StatusOK), member.ID, finalName)
	assertTitle(memberCookie, finalName)
}
