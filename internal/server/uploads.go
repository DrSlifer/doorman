package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"time"
)

const maxUploadBytes = 10 << 20 // 10 MB

// allowedImageTypes maps sniffed content types to the stored file extension.
// SVG is deliberately absent: an SVG can carry script.
var allowedImageTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

var extContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

var uploadNameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(png|jpg|gif|webp)$`)

var errBadImage = errors.New("only PNG, JPEG, GIF and WebP images are allowed")
var errTooLarge = errors.New("image is larger than 10 MB")

// saveUpload validates an image by its content and stores it under a random
// name. It returns the stored file name.
func saveUpload(dir string, r io.Reader) (string, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		if errors.Is(err, io.EOF) {
			return "", errBadImage
		}
		return "", err
	}
	head = head[:n]
	ext, ok := allowedImageTypes[http.DetectContentType(head)]
	if !ok {
		return "", errBadImage
	}

	name := randomHex(16) + ext
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	if _, err := tmp.Write(head); err != nil {
		tmp.Close()
		return "", err
	}
	written, err := io.Copy(tmp, io.LimitReader(r, maxUploadBytes-int64(n)+1))
	if err != nil {
		tmp.Close()
		return "", err
	}
	if int64(n)+written > maxUploadBytes {
		tmp.Close()
		return "", errTooLarge
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return "", err
	}
	return name, os.Rename(tmp.Name(), uploadPath(dir, name))
}

// handleUploadCreate accepts a multipart "file" field from the admin editor
// and responds with the URL to embed in Markdown.
func (s *Server) handleUploadCreate(w http.ResponseWriter, r *http.Request) {
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+1<<20) // allow for multipart overhead
	f, _, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSON(http.StatusRequestEntityTooLarge, map[string]string{"error": errTooLarge.Error()})
			return
		}
		writeJSON(http.StatusBadRequest, map[string]string{"error": "no file in upload"})
		return
	}
	defer f.Close()

	name, err := saveUpload(s.cfg.UploadsDir, f)
	switch {
	case errors.Is(err, errBadImage):
		writeJSON(http.StatusUnsupportedMediaType, map[string]string{"error": err.Error()})
		return
	case errors.Is(err, errTooLarge):
		writeJSON(http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
		return
	case err != nil:
		s.log.Error("save upload", "err", err)
		writeJSON(http.StatusInternalServerError, map[string]string{"error": "could not save image"})
		return
	}
	s.log.Info("image uploaded", "file", name)
	writeJSON(http.StatusOK, map[string]string{"url": PathPrefix + "/uploads/" + name})
}

// handleUpload serves a stored image on either port.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m := uploadNameRe.FindStringSubmatch(name)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(uploadPath(s.cfg.UploadsDir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", extContentTypes["."+m[1]])
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Names are random and never reused, so the content never changes.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// referencedUploads returns every upload name used by any announcement.
func (s *Server) referencedUploads(ctx context.Context) (map[string]bool, error) {
	anns, err := s.store.ListAnnouncements(ctx)
	if err != nil {
		return nil, err
	}
	refs := map[string]bool{}
	for _, a := range anns {
		for _, n := range uploadRefs(a.Body) {
			refs[n] = true
		}
	}
	return refs, nil
}

// releaseUploads deletes images that oldBody referenced and that no
// announcement references any more. Call it after an update or delete.
func (s *Server) releaseUploads(ctx context.Context, oldBody string) {
	names := uploadRefs(oldBody)
	if len(names) == 0 {
		return
	}
	refs, err := s.referencedUploads(ctx)
	if err != nil {
		s.log.Error("check image references", "err", err)
		return
	}
	for _, n := range names {
		if refs[n] {
			continue
		}
		if err := os.Remove(uploadPath(s.cfg.UploadsDir, n)); err == nil {
			s.log.Info("deleted unused image", "file", n)
		}
	}
}

// uploadGracePeriod protects images uploaded into an editor that hasn't been
// saved yet from the periodic sweep.
const uploadGracePeriod = 24 * time.Hour

// SweepUploads deletes images that no announcement references and that are
// older than the grace period, plus abandoned temp files.
func (s *Server) SweepUploads(ctx context.Context) {
	refs, err := s.referencedUploads(ctx)
	if err != nil {
		s.log.Error("sweep uploads", "err", err)
		return
	}
	entries, err := os.ReadDir(s.cfg.UploadsDir)
	if err != nil {
		s.log.Error("sweep uploads", "err", err)
		return
	}
	cutoff := s.now().Add(-uploadGracePeriod)
	for _, e := range entries {
		name := e.Name()
		isTemp := len(name) > 8 && name[:8] == ".upload-"
		if !isTemp && (!uploadNameRe.MatchString(name) || refs[name]) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(uploadPath(s.cfg.UploadsDir, name)); err == nil {
			s.log.Info("deleted unused image", "file", name)
		}
	}
}
