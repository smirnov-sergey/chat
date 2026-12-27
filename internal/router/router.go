package router

import (
	"net/http"

	"chat/internal/handlers"
)

func New(
	userHandler *handlers.UserHandler,
	conversationHandler *handlers.ConversationHandler,
	conversationMessageHandler *handlers.ConversationMessageHandler,
	conversationEventsHandler *handlers.ConversationEventsHandler,
	notificationHandler *handlers.NotificationHandler,
) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", handlers.Health)
	routesAuth(mux, userHandler)
	routesUsers(mux, userHandler)
	routesConversations(mux, conversationHandler)
	routesConversationMessages(mux, conversationMessageHandler)
	routesConversationEvents(mux, conversationEventsHandler)
	routesNotifications(mux, notificationHandler)

	return mux
}

func routesAuth(mux *http.ServeMux, userHandler *handlers.UserHandler) {
	mux.HandleFunc("POST /auth/register", userHandler.Register)
	mux.HandleFunc("POST /auth/login", userHandler.Login)
	mux.HandleFunc("POST /auth/logout", userHandler.Logout)
}

func routesUsers(mux *http.ServeMux, userHandler *handlers.UserHandler) {
	mux.HandleFunc("GET /users/me", userHandler.GetMe)
	mux.HandleFunc("GET /users/search", userHandler.Search)
	mux.HandleFunc("GET /users/{id}", userHandler.GetByID)
	mux.HandleFunc("PUT /users/{id}/photo", userHandler.UploadPhoto)
	mux.HandleFunc("GET /users/{id}/photo", userHandler.GetPhoto)
	mux.HandleFunc("DELETE /users/{id}/photo", userHandler.DeletePhoto)
}

func routesConversations(mux *http.ServeMux, conversationHandler *handlers.ConversationHandler) {
	mux.HandleFunc("POST /conversations/direct", conversationHandler.CreateDirect)
	mux.HandleFunc("POST /conversations/personal", conversationHandler.CreatePersonal)
	mux.HandleFunc("POST /conversations/group", conversationHandler.CreateGroup)
	mux.HandleFunc("GET /conversations/{id}", conversationHandler.GetByID)
	mux.HandleFunc("GET /conversations/{id}/group", conversationHandler.GetGroupByID)
	mux.HandleFunc("GET /conversations/{id}/group/members", conversationHandler.ListGroupMembers)
	mux.HandleFunc("PATCH /conversations/{id}/group/name", conversationHandler.RenameGroup)
	mux.HandleFunc("PUT /conversations/{id}/group/owner", conversationHandler.TransferGroupOwnership)
	mux.HandleFunc("GET /conversations", conversationHandler.ListByUser)
	mux.HandleFunc("POST /conversations/{id}/invitations", conversationHandler.CreateInvitations)
	mux.HandleFunc("DELETE /conversations/{id}/members/{user_id}", conversationHandler.RemoveMember)
	mux.HandleFunc("POST /conversations/{id}/invite", conversationHandler.CreateGroupInvite)
	mux.HandleFunc("DELETE /conversations/{id}/invite", conversationHandler.RevokeGroupInvite)
	mux.HandleFunc("POST /conversations/join", conversationHandler.JoinByInvite)
	mux.HandleFunc("GET /conversations/invitations", conversationHandler.ListPendingGroupInvitations)
	mux.HandleFunc("PATCH /conversations/invitations/{id}", conversationHandler.RespondToInvitation)
}

func routesConversationMessages(mux *http.ServeMux, conversationMessageHandler *handlers.ConversationMessageHandler) {
	mux.HandleFunc("POST /conversations/{id}/messages", conversationMessageHandler.Create)
	mux.HandleFunc("GET /conversations/{id}/messages", conversationMessageHandler.List)
	mux.HandleFunc("GET /conversations/{id}/messages/search", conversationMessageHandler.Search)
	mux.HandleFunc("PATCH /conversations/{id}/messages/{message_id}", conversationMessageHandler.Edit)
	mux.HandleFunc("DELETE /conversations/{id}/messages/{message_id}", conversationMessageHandler.Delete)
	mux.HandleFunc("GET /conversations/{id}/messages/{message_id}/readers", conversationMessageHandler.ListGroupMessageReaders)
	mux.HandleFunc("GET /conversations/{id}/messages/{message_id}/files/{file_id}", conversationMessageHandler.GetFile)
	mux.HandleFunc("PUT /conversations/{id}/messages/read-marker", conversationMessageHandler.AdvanceReadMarker)
}

func routesConversationEvents(mux *http.ServeMux, conversationEventsHandler *handlers.ConversationEventsHandler) {
	mux.HandleFunc("GET /conversations/events", conversationEventsHandler.StreamList)
	mux.HandleFunc("GET /conversations/{id}/events", conversationEventsHandler.Stream)
}

func routesNotifications(mux *http.ServeMux, notificationHandler *handlers.NotificationHandler) {
	mux.HandleFunc("GET /notifications", notificationHandler.ListByRecipient)
	mux.HandleFunc("PUT /notifications/{id}/read", notificationHandler.MarkRead)
}
