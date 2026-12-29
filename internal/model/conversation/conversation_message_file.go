package conversation

import "io"

type MessageFileReader interface {
	io.ReadSeeker
	io.ReaderAt
}

type MessageFileUpload struct {
	Filename string
	File     MessageFileReader
}

type MessageFile struct {
	ID                    int64
	ConversationMessageID int64
	StorageKey            string `json:"-"`
	Filename              string
	Size                  int64
	MimeType              string
	FileSHA256            []byte `json:"-"`
	Metadata              FileMetadata
}

type FileMetadata struct {
	ImageWidth  int `json:"image_width,omitempty"`
	ImageHeight int `json:"image_height,omitempty"`
}
