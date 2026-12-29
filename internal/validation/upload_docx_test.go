package validation_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"chat/internal/model/conversation"
	"chat/internal/validation"
)

const docxMimeType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

type archiveEntry struct {
	name, content string
}

func docxEntries() []archiveEntry {
	return []archiveEntry{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="` + docxMimeType + `.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Document</w:t></w:r></w:p></w:body></w:document>`},
	}
}

func encodeDOCX(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, entry := range entries {
		part, err := writer.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, entry.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestValidateUploadDOCX(t *testing.T) {
	data := encodeDOCX(t, docxEntries())
	for _, filename := range []string{"Документ.docx", "document.DOCX"} {
		t.Run(filename, func(t *testing.T) {
			file := bytes.NewReader(data)
			if _, err := file.Seek(1, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			got, err := validation.ValidateUpload(filename, file, int64(len(data)))
			if err != nil || got == nil {
				t.Fatalf("validate = (%+v, %v)", got, err)
			}
			if got.Filename != filename || got.Size != int64(len(data)) || got.MimeType != docxMimeType ||
				got.Metadata != (conversation.FileMetadata{}) {
				t.Fatalf("unexpected DOCX metadata: %+v", got)
			}
			if actual, err := io.ReadAll(file); err != nil || !bytes.Equal(actual, data) {
				t.Fatal("validated DOCX must be rewound and retain its original bytes")
			}
		})
	}
}

func TestValidateUploadDOCXRejectsInvalidContent(t *testing.T) {
	data := encodeDOCX(t, docxEntries())
	macroEnabled := docxEntries()
	macroEnabled[0].content = strings.ReplaceAll(macroEnabled[0].content, docxMimeType+".main+xml", "application/vnd.ms-word.document.macroEnabled.main+xml")
	xlsx := docxEntries()
	xlsx[0].content = strings.ReplaceAll(xlsx[0].content, "/word/document.xml", "/xl/workbook.xml")
	xlsx[0].content = strings.ReplaceAll(xlsx[0].content, docxMimeType+".main+xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml")
	xlsx[2].name = "xl/workbook.xml"
	invalidManifest := docxEntries()
	invalidManifest[0].content = "<Types>"
	wrongNamespace := docxEntries()
	wrongNamespace[0].content = strings.ReplaceAll(wrongNamespace[0].content, "http://schemas.openxmlformats.org/package/2006/content-types", "urn:invalid")
	duplicateType := docxEntries()
	duplicateType[0].content = strings.ReplaceAll(duplicateType[0].content, "</Types>", `<Override PartName="/word/document.xml" ContentType="`+docxMimeType+`.main+xml"/></Types>`)
	emptyDocument := docxEntries()
	emptyDocument[2].content = ""
	for _, tt := range []struct {
		name, filename string
		data           []byte
		want           error
	}{
		{"ordinary ZIP", "document.docx", encodeDOCX(t, []archiveEntry{{"note.txt", "text"}}), validation.ErrUnsupportedMimeType},
		{"XLSX disguised as DOCX", "document.docx", encodeDOCX(t, xlsx), validation.ErrUnsupportedMimeType},
		{"DOCM disguised as DOCX", "document.docx", encodeDOCX(t, macroEnabled), validation.ErrUnsupportedMimeType},
		{"missing main document", "document.docx", encodeDOCX(t, docxEntries()[:2]), validation.ErrUnsupportedMimeType},
		{"missing manifest", "document.docx", encodeDOCX(t, docxEntries()[1:]), validation.ErrUnsupportedMimeType},
		{"missing relationships", "document.docx", encodeDOCX(t, []archiveEntry{docxEntries()[0], docxEntries()[2]}), validation.ErrUnsupportedMimeType},
		{"truncated ZIP", "document.docx", data[:len(data)-22], validation.ErrUnsupportedMimeType},
		{"text disguised as DOCX", "document.docx", []byte("not a DOCX"), validation.ErrUnsupportedMimeType},
		{"PDF disguised as DOCX", "document.docx", []byte("%PDF-1.4\n%%EOF\n"), validation.ErrUnsupportedFileExtension},
		{"DOCX disguised as PDF", "document.pdf", data, validation.ErrUnsupportedFileExtension},
		{"DOCX without extension", "document", data, validation.ErrUnsupportedFileExtension},
		{"invalid manifest", "document.docx", encodeDOCX(t, invalidManifest), validation.ErrInvalidDOCX},
		{"wrong manifest namespace", "document.docx", encodeDOCX(t, wrongNamespace), validation.ErrInvalidDOCX},
		{"duplicate main content type", "document.docx", encodeDOCX(t, duplicateType), validation.ErrInvalidDOCX},
		{"duplicate archive entry", "document.docx", encodeDOCX(t, append(docxEntries(), docxEntries()[0])), validation.ErrInvalidDOCX},
		{"empty main document", "document.docx", encodeDOCX(t, emptyDocument), validation.ErrInvalidDOCX},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validation.ValidateUpload(tt.filename, bytes.NewReader(tt.data), int64(len(tt.data)))
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("validate = (%+v, %v), want (nil, %v)", got, err, tt.want)
			}
		})
	}
	if got, err := validation.ValidateUpload("document.docx", bytes.NewReader(data), int64(len(data)-1)); got != nil || !errors.Is(err, validation.ErrFileTooLarge) {
		t.Fatalf("validate = (%+v, %v), want file size error", got, err)
	}
}

func TestValidateUploadDOCXRejectsArchiveOutsideLimits(t *testing.T) {
	largeManifest := docxEntries()
	largeManifest[0].content += strings.Repeat(" ", 1<<20)
	manyFiles := docxEntries()
	for i := 0; i < 10_000; i++ {
		manyFiles = append(manyFiles, archiveEntry{name: fmt.Sprintf("word/media/%d", i)})
	}
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"large manifest", encodeDOCX(t, largeManifest)},
		{"too many files", encodeDOCX(t, manyFiles)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validation.ValidateUpload("document.docx", bytes.NewReader(tt.data), int64(len(tt.data)))
			if got != nil || !errors.Is(err, validation.ErrInvalidDOCX) {
				t.Fatalf("validate = (%+v, %v), want invalid DOCX error", got, err)
			}
		})
	}
}

func TestValidateUploadDOCXRejectsExcessiveUncompressedSize(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	// An untrusted ZIP header can advertise a huge expanded size in a small archive.
	if _, err := writer.CreateRaw(&zip.FileHeader{Name: "word/media/large", Method: zip.Deflate, UncompressedSize64: (100 << 20) + 1}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := validation.ValidateUpload("document.docx", bytes.NewReader(data.Bytes()), int64(data.Len()))
	if got != nil || !errors.Is(err, validation.ErrInvalidDOCX) {
		t.Fatalf("validate = (%+v, %v), want invalid DOCX error", got, err)
	}
}
