package files

import (
	"mime"
	"path"
	"strings"
)

// types maps extensions to media types the same way on every system: the server's own table differs between
// Linux images and Windows. A file's type is decided here, from its name, never taken from the client.
var types = map[string]string{
	"pdf": "application/pdf", "txt": "text/plain", "csv": "text/csv", "md": "text/markdown", "json": "application/json",
	"xml": "application/xml", "html": "text/html", "htm": "text/html", "rtf": "application/rtf", "log": "text/plain",
	"doc": "application/msword", "docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xls": "application/vnd.ms-excel", "xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"ppt": "application/vnd.ms-powerpoint", "pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"odt": "application/vnd.oasis.opendocument.text", "ods": "application/vnd.oasis.opendocument.spreadsheet",
	"odp": "application/vnd.oasis.opendocument.presentation",
	"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp", "bmp": "image/bmp",
	"svg": "image/svg+xml", "heic": "image/heic", "tif": "image/tiff", "tiff": "image/tiff", "ico": "image/x-icon",
	"mp4": "video/mp4", "webm": "video/webm", "mov": "video/quicktime", "mkv": "video/x-matroska", "avi": "video/x-msvideo",
	"mp3": "audio/mpeg", "wav": "audio/wav", "ogg": "audio/ogg", "m4a": "audio/mp4", "flac": "audio/flac", "aac": "audio/aac",
	"zip": "application/zip", "7z": "application/x-7z-compressed", "tar": "application/x-tar", "gz": "application/gzip",
	"rar": "application/vnd.rar",
}

// extension is a name's extension in lower case, without the dot.
func extension(name string) string {
	e := path.Ext(name)
	if e == name {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(e, "."))
}

// mediaType is the media type of a file by its name.
func mediaType(name string) string {
	e := extension(name)
	if t, ok := types[e]; ok {
		return t
	}
	if t := mime.TypeByExtension("." + e); e != "" && t != "" {
		if base, _, err := mime.ParseMediaType(t); err == nil {
			return base
		}
	}
	return "application/octet-stream"
}
