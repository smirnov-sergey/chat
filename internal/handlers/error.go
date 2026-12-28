package handlers

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"

	"chat/internal/model/conversation"
	"chat/internal/model/notification"
	"chat/internal/model/session"
	"chat/internal/model/user"
	"chat/internal/photo"
	"chat/internal/validation"
)

var (
	errInternalServer            = errors.New("internal server error")
	errCrossOriginRequest        = errors.New("cross-origin request blocked")
	errInvalidUserID             = errors.New("invalid user ID")
	errInvalidConversationID     = errors.New("invalid conversation ID")
	errInvalidMessageID          = errors.New("invalid message ID")
	errInvalidFileID             = errors.New("invalid file ID")
	errInvalidNotificationID     = errors.New("invalid notification ID")
	errConflictingMessageCursors = errors.New("before_id and after_id cannot be combined")
	errAccessDenied              = errors.New("access denied")
	errTooManyRequests           = errors.New("too many requests")
)

type httpError struct {
	stage string
	err   error
}

func recordHTTPError(w http.ResponseWriter, stage string, err error) {
	if writer, ok := w.(*statusResponseWriter); ok {
		writer.internalErrors = append(writer.internalErrors, httpError{stage: stage, err: err})
	}
}

func crossOriginDenied(w http.ResponseWriter, _ *http.Request) {
	handleError(w, errCrossOriginRequest)
}

func handleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conversation.ErrOwnerRequired):
		writeError(w, http.StatusForbidden, conversation.ErrOwnerRequired)
	case errors.Is(err, conversation.ErrOwnerCannotLeave):
		writeError(w, http.StatusConflict, conversation.ErrOwnerCannotLeave)
	case errors.Is(err, conversation.ErrMemberLimit):
		writeError(w, http.StatusConflict, conversation.ErrMemberLimit)
	case errors.Is(err, conversation.ErrInvitationAlreadyAnswered):
		writeError(w, http.StatusConflict, conversation.ErrInvitationAlreadyAnswered)
	case errors.Is(err, conversation.ErrClientMessageIDConflict):
		writeError(w, http.StatusConflict, conversation.ErrClientMessageIDConflict)
	case errors.Is(err, conversation.ErrMessageDeleted):
		writeError(w, http.StatusGone, conversation.ErrMessageDeleted)
	case errors.Is(err, conversation.ErrInvalidMessageDeletionScope):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidMessageDeletionScope)
	case errors.Is(err, conversation.ErrInvalidInvitationResponse):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidInvitationResponse)
	case errors.Is(err, conversation.ErrInvitationNotFound):
		writeError(w, http.StatusNotFound, conversation.ErrInvitationNotFound)
	case errors.Is(err, conversation.ErrInvalidInviteeList):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidInviteeList)
	case errors.Is(err, errTooManyRequests):
		writeError(w, http.StatusTooManyRequests, errTooManyRequests)
	case errors.Is(err, user.ErrNotFound):
		writeError(w, http.StatusNotFound, user.ErrNotFound)
	case errors.Is(err, conversation.ErrNotFound):
		writeError(w, http.StatusNotFound, conversation.ErrNotFound)
	case errors.Is(err, conversation.ErrMessageFileNotFound):
		writeError(w, http.StatusNotFound, conversation.ErrMessageFileNotFound)
	case errors.Is(err, notification.ErrNotFound):
		writeError(w, http.StatusNotFound, notification.ErrNotFound)
	case errors.Is(err, notification.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, notification.ErrInvalidCursor)
	case errors.Is(err, conversation.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidCursor)
	case errors.Is(err, conversation.ErrInvalidListCursor):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidListCursor)
	case errors.Is(err, conversation.ErrInvalidAfterCursor):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidAfterCursor)
	case errors.Is(err, errConflictingMessageCursors):
		writeError(w, http.StatusBadRequest, errConflictingMessageCursors)
	case errors.Is(err, conversation.ErrInvalidParticipants):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidParticipants)
	case errors.Is(err, conversation.ErrInvalidGroupInvitees):
		writeError(w, http.StatusBadRequest, conversation.ErrInvalidGroupInvitees)
	case errors.Is(err, validation.ErrInvalidConversationGroupName):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidConversationGroupName)
	case errors.Is(err, user.ErrPhotoNotFound):
		writeError(w, http.StatusNotFound, user.ErrPhotoNotFound)
	case errors.Is(err, errInvalidUserID):
		writeError(w, http.StatusBadRequest, errInvalidUserID)
	case errors.Is(err, errInvalidConversationID):
		writeError(w, http.StatusBadRequest, errInvalidConversationID)
	case errors.Is(err, errInvalidMessageID):
		writeError(w, http.StatusBadRequest, errInvalidMessageID)
	case errors.Is(err, errInvalidFileID):
		writeError(w, http.StatusBadRequest, errInvalidFileID)
	case errors.Is(err, errInvalidNotificationID):
		writeError(w, http.StatusBadRequest, errInvalidNotificationID)
	case errors.Is(err, errAccessDenied):
		writeError(w, http.StatusForbidden, errAccessDenied)
	case errors.Is(err, errCrossOriginRequest):
		writeError(w, http.StatusForbidden, errCrossOriginRequest)
	case errors.Is(err, errInvalidRequestBody):
		writeError(w, http.StatusBadRequest, errInvalidRequestBody)
	case errors.Is(err, errRequestBodyTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, errRequestBodyTooLarge)
	case errors.Is(err, errUnsupportedMediaType):
		writeError(w, http.StatusUnsupportedMediaType, errUnsupportedMediaType)
	case errors.Is(err, errUnsupportedMessageMediaType):
		writeError(w, http.StatusUnsupportedMediaType, errUnsupportedMessageMediaType)
	case errors.Is(err, validation.ErrFileTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, validation.ErrFileTooLarge)
	case errors.Is(err, validation.ErrUnsupportedMimeType):
		writeError(w, http.StatusUnsupportedMediaType, validation.ErrUnsupportedMimeType)
	case errors.Is(err, validation.ErrUnsupportedFileExtension):
		writeError(w, http.StatusUnsupportedMediaType, validation.ErrUnsupportedFileExtension)
	case errors.Is(err, validation.ErrFileRequired):
		writeError(w, http.StatusBadRequest, validation.ErrFileRequired)
	case errors.Is(err, validation.ErrInvalidFilename):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidFilename)
	case errors.Is(err, validation.ErrInvalidFileSize):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidFileSize)
	case errors.Is(err, validation.ErrInvalidImage):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidImage)
	case errors.Is(err, validation.ErrInvalidImageDimensions):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidImageDimensions)
	case errors.Is(err, errUnsupportedPhotoMediaType):
		writeError(w, http.StatusUnsupportedMediaType, errUnsupportedPhotoMediaType)
	case errors.Is(err, photo.ErrFileTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, photo.ErrFileTooLarge)
	case errors.Is(err, photo.ErrInvalidImage):
		writeError(w, http.StatusBadRequest, photo.ErrInvalidImage)
	case errors.Is(err, photo.ErrInvalidDimensions):
		writeError(w, http.StatusBadRequest, photo.ErrInvalidDimensions)
	case errors.Is(err, validation.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidUsername)
	case errors.Is(err, validation.ErrInvalidConversationMessageText):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidConversationMessageText)
	case errors.Is(err, validation.ErrInvalidMessageSearchQuery):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidMessageSearchQuery)
	case errors.Is(err, validation.ErrInvalidClientMessageID):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidClientMessageID)
	case errors.Is(err, validation.ErrInvalidName):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidName)
	case errors.Is(err, validation.ErrInvalidPassword):
		writeError(w, http.StatusBadRequest, validation.ErrInvalidPassword)
	case errors.Is(err, session.ErrInvalid):
		writeError(w, http.StatusUnauthorized, session.ErrInvalid)
	case errors.Is(err, user.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, user.ErrInvalidCredentials)
	case errors.Is(err, user.ErrUsernameTaken):
		writeError(w, http.StatusConflict, user.ErrUsernameTaken)
	default:
		recordHTTPError(w, "handle_request", err)
		writeError(w, http.StatusInternalServerError, errInternalServer)
	}
}

func logHTTPError(ctx context.Context, logger *slog.Logger, requestID string, failure httpError) {
	err := failure.err
	cause := err
	for next := errors.Unwrap(cause); next != nil; next = errors.Unwrap(cause) {
		cause = next
	}

	attrs := []slog.Attr{
		slog.String("request_id", requestID),
		slog.String("stage", failure.stage),
		slog.String("error_type", fmt.Sprintf("%T", cause)),
	}

	var sqlError interface{ SQLState() string }
	var pathError *fs.PathError
	var networkError *net.OpError

	switch {
	case errors.As(err, &sqlError):
		attrs = append(attrs, slog.String("sqlstate", sqlError.SQLState()))
	case errors.As(err, &pathError):
		attrs = append(attrs, slog.String("operation", pathError.Op))
	case errors.As(err, &networkError):
		attrs = append(attrs, slog.String("operation", networkError.Op))
	}

	logger.LogAttrs(ctx, slog.LevelError, "internal HTTP error", attrs...)
}
