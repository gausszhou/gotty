package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/gausszhou/gotty/internal/pasteimage"
)

const (
	// These mirror opencode's local-attachment budget: at most 32 paths and
	// 20 MiB total per paste, so every path this endpoint emits is something
	// opencode will actually read and attach.
	maxPasteImageCount     = 32
	maxPasteImageBytes     = 20 << 20
	maxPasteImageBodyBytes = 28 << 20 // base64 of 20 MiB plus JSON overhead
)

type pasteImagePayload struct {
	Data string `json:"data"`
}

type pasteImagesRequest struct {
	Images []pasteImagePayload `json:"images"`
}

type pasteImagesResponse struct {
	Paths     []string `json:"paths"`
	Written   int      `json:"written"`
	Bracketed bool     `json:"bracketed"`
}

type pasteImage struct {
	data []byte
	ext  string
}

// handlePasteImages implements POST /api/sessions/{id}/paste-image: accept
// browser-pasted images, store them as server-side temp files, and paste their
// absolute paths into the PTY. opencode (and other path-aware TUIs) read those
// paths at paste time and turn them into attachments.
//
// Honor --permit-write: read-only deployments reject the paste with 403.
func (server *Server) handlePasteImages(w http.ResponseWriter, r *http.Request) {
	if !server.options.PermitWrite {
		writeError(w, http.StatusForbidden, "write is disabled (--permit-write=false)")
		return
	}

	sess, err := server.manager.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	var req pasteImagesRequest
	if err := decodeJSON(w, r, &req, maxPasteImageBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if len(req.Images) == 0 {
		writeError(w, http.StatusBadRequest, "images must not be empty")
		return
	}
	if len(req.Images) > maxPasteImageCount {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("too many images (max %d)", maxPasteImageCount))
		return
	}

	images := make([]pasteImage, 0, len(req.Images))
	total := 0
	for i, item := range req.Images {
		raw, err := base64.StdEncoding.DecodeString(item.Data)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("image %d: invalid base64 data", i))
			return
		}
		if len(raw) == 0 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("image %d: empty data", i))
			return
		}
		ext, ok := pasteimage.Sniff(raw)
		if !ok {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("image %d: unsupported image format", i))
			return
		}
		total += len(raw)
		if total > maxPasteImageBytes {
			writeError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("images exceed %d bytes", maxPasteImageBytes))
			return
		}
		images = append(images, pasteImage{data: raw, ext: ext})
	}

	// Keep save and injection atomic with respect to other image pastes: a
	// second request's eviction must not remove files whose paths this request
	// has not injected yet (docs/feat/0013 §2.3).
	server.pasteMu.Lock()
	defer server.pasteMu.Unlock()

	paths := make([]string, 0, len(images))
	for _, image := range images {
		path, err := server.pasteImages.Save(image.data, image.ext)
		if err != nil {
			server.pasteImages.Discard(paths)
			if errors.Is(err, pasteimage.ErrImageTooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, err.Error())
				return
			}
			log.Printf("Failed to store pasted image: %s", err)
			writeError(w, http.StatusInternalServerError, "failed to store image")
			return
		}
		paths = append(paths, path)
	}

	written, err := sess.Paste(pasteimage.PathsText(paths), false)
	if err != nil {
		server.pasteImages.Discard(paths)
		writeInputError(w, sess, err)
		return
	}

	writeJSON(w, http.StatusOK, pasteImagesResponse{
		Paths:     paths,
		Written:   written,
		Bracketed: sess.BracketedPaste(),
	})
}
