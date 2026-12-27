package handlers

import (
	"errors"
	"mime"
	"net/http"
	"time"

	"chat/internal/model/session"
)

const messageFileTransferTimeout = 60 * time.Second

func setMessageFileTransferDeadline(w http.ResponseWriter, upload bool) error {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(messageFileTransferTimeout)

	if upload {
		if err := controller.SetReadDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}

	if err := controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}

	return nil
}

func (h *ConversationMessageHandler) GetFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	messageID, ok := parsePositiveID(r.PathValue("message_id"))
	if !ok {
		handleError(w, errInvalidMessageID)
		return
	}

	fileID, ok := parsePositiveID(r.PathValue("file_id"))
	if !ok {
		handleError(w, errInvalidFileID)
		return
	}

	if err := setMessageFileTransferDeadline(w, false); err != nil {
		handleError(w, err)
		return
	}

	download, err := h.conversationMessageService.GetFile(r.Context(), conversationID, currentUserID, messageID, fileID)
	if err != nil {
		handleError(w, err)
		return
	}

	defer download.File.Close()

	file := download.MessageFile
	disposition := "attachment"

	if file.MimeType == "image/jpeg" || file.MimeType == "image/png" {
		disposition = "inline"
	}

	w.Header().Set("Content-Type", file.MimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.Filename}))
	http.ServeContent(w, r, file.Filename, time.Time{}, download.File)
}
