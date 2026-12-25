// SPDX-License-Identifier: Elastic-2.0

package wire

import "github.com/google/uuid"

// FeatureFiles is the feature of the hello of a runner that downloads the files
// of a start frame.
const FeatureFiles = "files"

// The files a message of the conversation may hold, and how many a start frame
// carries at most.
const (
	MaxFileBytes = 10 << 20
	MaxFiles     = 20

	MediaPNG  = "image/png"
	MediaJPEG = "image/jpeg"
	MediaWebP = "image/webp"
	MediaPDF  = "application/pdf"
	MediaText = "text/plain"
)

// FileDir is the folder of the files in the directory where the agent starts.
const FileDir = "files"

var fileExtensions = map[string]string{
	MediaPNG: "png", MediaJPEG: "jpg", MediaWebP: "webp", MediaPDF: "pdf", MediaText: "txt",
}

// File is one file of a start frame. Its content is downloaded.
type File struct {
	ID        uuid.UUID `json:"id"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
}

// FileName is the name a file has on disk, from its ID and type only, never
// from what a person called it. It is empty for an unknown type.
func FileName(id uuid.UUID, mediaType string) string {
	ext, ok := fileExtensions[mediaType]
	if !ok {
		return ""
	}
	return id.String() + "." + ext
}

// FilePath is where a file lies, relative to the directory of the agent.
func FilePath(id uuid.UUID, mediaType string) string {
	return FileDir + "/" + FileName(id, mediaType)
}
