package dto_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
)

func TestToConversationMessageResponse(t *testing.T) {
	clientMessageID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	editedAt := time.Date(2026, 11, 23, 16, 0, 0, 123456000, time.FixedZone("UTC+3", 3*60*60))
	message := conversation.Message{
		ID: 9, ConversationID: 7, SenderUserID: 42, SenderUsername: "anna", Kind: conversation.MessageKindSent, Text: " Привет\n", ClientMessageID: &clientMessageID,
		CreatedAt:        time.Date(2026, 11, 23, 15, 0, 0, 123456000, time.FixedZone("UTC+3", 3*60*60)),
		EditedAt:         &editedAt,
		OriginalTextHash: make([]byte, 32),
	}
	original := message
	response := dto.ToConversationMessageResponse(&message)
	if !reflect.DeepEqual(message, original) || response.CreatedAt.Location() != time.UTC || response.EditedAt == nil || response.EditedAt.Location() != time.UTC {
		t.Fatal("conversion must use UTC without modifying the source")
	}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"id": "9", "conversation_id": "7", "sender_user_id": "42", "sender_username": `"anna"`, "kind": `"sent"`,
		"client_message_id": `"0c9346c6-bc87-4a2d-b813-22c4110d3a14"`,
		"text":              `" Привет\n"`, "created_at": `"2026-11-23T12:00:00.123456Z"`,
		"edited_at": `"2026-11-23T13:00:00.123456Z"`,
	}
	if len(fields) != len(want) {
		t.Fatalf("unexpected fields: %s", data)
	}
	for name, value := range want {
		if string(fields[name]) != value {
			t.Errorf("field %s = %s, want %s", name, fields[name], value)
		}
	}
}

func TestToConversationMessageResponseOmitsAbsentEditedAt(t *testing.T) {
	for _, kind := range []conversation.MessageKind{conversation.MessageKindSent, conversation.MessageKindJoinedByLink} {
		message := conversation.Message{Kind: kind}
		data, err := json.Marshal(dto.ToConversationMessageResponse(&message))
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["edited_at"]; ok {
			t.Fatalf("unedited message contains edit timestamp: %s", data)
		}
	}
}

func TestToConversationMessageResponseOmitsAbsentClientMessageID(t *testing.T) {
	message := conversation.Message{Kind: conversation.MessageKindJoinedByLink}
	data, err := json.Marshal(dto.ToConversationMessageResponse(&message))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["client_message_id"]; ok {
		t.Fatalf("system message contains client ID: %s", data)
	}
}

func TestToConversationMessageResponseFile(t *testing.T) {
	message := conversation.Message{File: &conversation.MessageFile{
		ID: 11, ConversationMessageID: 9, StorageKey: "internal-key", Filename: "photo.png",
		Size: 128, MimeType: "image/png", FileSHA256: make([]byte, 32),
		Metadata: conversation.FileMetadata{ImageWidth: 32, ImageHeight: 16},
	}}
	data, err := json.Marshal(dto.ToConversationMessageResponse(&message))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	want := `{"id":11,"filename":"photo.png","size":128,"mime_type":"image/png","metadata":{"image_width":32,"image_height":16}}`
	if string(fields["file"]) != want {
		t.Fatalf("file = %s, want %s", fields["file"], want)
	}
}
