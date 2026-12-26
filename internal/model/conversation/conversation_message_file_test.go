package conversation_test

import (
	"encoding/json"
	"strings"
	"testing"

	"chat/internal/model/conversation"
)

func TestFileMetadataJSON(t *testing.T) {
	for _, tt := range []struct {
		name     string
		metadata conversation.FileMetadata
		want     string
	}{
		{"empty", conversation.FileMetadata{}, `{}`},
		{"image", conversation.FileMetadata{ImageWidth: 1920, ImageHeight: 1080}, `{"image_width":1920,"image_height":1080}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(tt.metadata)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Fatalf("metadata JSON = %s, want %s", data, tt.want)
			}
			var actual conversation.FileMetadata
			if err := json.Unmarshal(data, &actual); err != nil {
				t.Fatal(err)
			}
			if actual != tt.metadata {
				t.Fatalf("decoded metadata = %+v, want %+v", actual, tt.metadata)
			}
		})
	}
}

func TestMessageFileJSONExcludesStorageDetails(t *testing.T) {
	file := conversation.MessageFile{
		ID: 1, StorageKey: "internal-file-key", Filename: "photo.png", FileSHA256: make([]byte, 32),
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["StorageKey"]; exists || strings.Contains(string(data), file.StorageKey) {
		t.Fatal("JSON must not contain the internal storage key")
	}
	if _, exists := fields["FileSHA256"]; exists {
		t.Fatal("JSON must not contain the internal file hash")
	}
}
