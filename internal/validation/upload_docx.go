package validation

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
)

const (
	docxMimeType            = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	docxMainContentType     = docxMimeType + ".main+xml"
	maxDOCXArchiveFiles     = 10_000
	maxDOCXUncompressedSize = 100 << 20
	maxDOCXManifestSize     = 1 << 20
)

func validateDOCX(file io.ReaderAt, size int64) error {
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupportedMimeType, err)
	}
	if len(archive.File) > maxDOCXArchiveFiles {
		return fmt.Errorf("%w: archive contains too many files", ErrInvalidDOCX)
	}

	required := map[string]*zip.File{
		"[Content_Types].xml": nil,
		"_rels/.rels":         nil,
		"word/document.xml":   nil,
	}
	var uncompressedSize uint64
	for _, entry := range archive.File {
		if entry.UncompressedSize64 > maxDOCXUncompressedSize-uncompressedSize {
			return fmt.Errorf("%w: archive uncompressed content exceeds maximum size", ErrInvalidDOCX)
		}
		uncompressedSize += entry.UncompressedSize64

		if previous, ok := required[entry.Name]; ok {
			if previous != nil || entry.FileInfo().IsDir() || entry.UncompressedSize64 == 0 || entry.Flags&1 != 0 {
				return fmt.Errorf("%w: invalid archive entry %s", ErrInvalidDOCX, entry.Name)
			}
			required[entry.Name] = entry
		}
	}
	for _, entry := range required {
		if entry == nil {
			return ErrUnsupportedMimeType
		}
	}

	return validateDOCXManifest(required["[Content_Types].xml"])
}

func validateDOCXManifest(entry *zip.File) error {
	if entry.UncompressedSize64 > maxDOCXManifestSize {
		return fmt.Errorf("%w: content types manifest exceeds maximum size", ErrInvalidDOCX)
	}
	reader, err := entry.Open()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDOCX, err)
	}
	defer reader.Close()

	data, err := io.ReadAll(io.LimitReader(reader, maxDOCXManifestSize+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDOCX, err)
	}
	if len(data) > maxDOCXManifestSize {
		return fmt.Errorf("%w: content types manifest exceeds maximum size", ErrInvalidDOCX)
	}
	var manifest struct {
		XMLName   xml.Name `xml:"http://schemas.openxmlformats.org/package/2006/content-types Types"`
		Overrides []struct {
			PartName    string `xml:"PartName,attr"`
			ContentType string `xml:"ContentType,attr"`
		} `xml:"http://schemas.openxmlformats.org/package/2006/content-types Override"`
	}
	if err := xml.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDOCX, err)
	}
	found := false
	for _, override := range manifest.Overrides {
		if override.PartName != "/word/document.xml" {
			continue
		}
		if found {
			return fmt.Errorf("%w: duplicate main document content type", ErrInvalidDOCX)
		}
		if override.ContentType != docxMainContentType {
			return ErrUnsupportedMimeType
		}
		found = true
	}
	if !found {
		return ErrUnsupportedMimeType
	}
	return nil
}
