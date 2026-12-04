package router

import (
	"net/http"

	"chat/internal/handlers"
)

func New(userHandler *handlers.UserHandler, conversationHandler *handlers.ConversationHandler, conversationMessageHandler *handlers.ConversationMessageHandler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handlers.Health)
	mux.HandleFunc("POST /auth/register", userHandler.Register)
	mux.HandleFunc("POST /auth/login", userHandler.Login)
	mux.HandleFunc("POST /auth/logout", userHandler.Logout)
	mux.HandleFunc("GET /users/{id}", userHandler.GetByID)
	mux.HandleFunc("PUT /users/{id}/photo", userHandler.UploadPhoto)
	mux.HandleFunc("GET /users/{id}/photo", userHandler.GetPhoto)
	mux.HandleFunc("DELETE /users/{id}/photo", userHandler.DeletePhoto)
	mux.HandleFunc("POST /conversations/direct", conversationHandler.CreateDirect)
	mux.HandleFunc("POST /conversations/personal", conversationHandler.CreatePersonal)
	mux.HandleFunc("POST /conversations/group", conversationHandler.CreateGroup)
	mux.HandleFunc("GET /conversations/{id}", conversationHandler.GetByID)
	mux.HandleFunc("GET /conversations", conversationHandler.ListByUser)
	mux.HandleFunc("POST /conversations/{id}/members", conversationHandler.AddMembers)
	mux.HandleFunc("DELETE /conversations/{id}/members/{user_id}", conversationHandler.RemoveMember)
	mux.HandleFunc("POST /conversations/{id}/messages", conversationMessageHandler.Create)
	mux.HandleFunc("GET /conversations/{id}/messages", conversationMessageHandler.List)
	return mux
}
