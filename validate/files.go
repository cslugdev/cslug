package validate

import (
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
)

// SniffType reads the first 512 bytes of an upload and returns its media type (without parameters).
func SniffType(f *multipart.FileHeader) string {
	file, err := f.Open()
	if err != nil {
		return ""
	}
	defer file.Close()
	head := make([]byte, 512)
	n, _ := file.Read(head)
	t, _, _ := strings.Cut(http.DetectContentType(head[:n]), ";")
	return strings.TrimSpace(t)
}

func humanSize(b int64) string {
	switch {
	case b >= 1<<30 && b%(1<<30) == 0:
		return fmt.Sprintf("%d GB", b>>30)
	case b >= 1<<20 && b%(1<<20) == 0:
		return fmt.Sprintf("%d MB", b>>20)
	case b >= 1<<10 && b%(1<<10) == 0:
		return fmt.Sprintf("%d KB", b>>10)
	}
	return fmt.Sprintf("%d B", b)
}
