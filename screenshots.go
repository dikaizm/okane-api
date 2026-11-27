package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// Website screenshots uploaded by agents (image URL, base64, or a local file via the stdio MCP proxy).
// Stored content-addressed under DATA_DIR/screenshots, served via signed URLs, returned to MCP clients as images.

const maxImageBytes = 10 << 20

const screenshotSelect = `SELECT s.id, s.website_id, w.company_id, s.page_url, s.viewport, s.label, s.note, s.mime,
	s.width, s.height, s.bytes, s.source, s.created_by, s.created_at FROM screenshots s JOIN websites w ON w.id = s.website_id`

func screenshotRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/websites/{id}/screenshots", listScreenshots)
	mux.HandleFunc("POST /api/websites/{id}/screenshots", uploadScreenshot)
	mux.HandleFunc("GET /api/screenshots/{id}/image", screenshotImage)
	mux.HandleFunc("DELETE /api/screenshots/{id}", deleteScreenshot)
	mux.HandleFunc("GET /files/screenshots/{id}", signedFile(screenshotImage))
}

func listScreenshots(w http.ResponseWriter, r *http.Request) {
	out, err := queryJSON(r.Context(), screenshotSelect+` WHERE s.website_id = $1 ORDER BY s.created_at DESC`, pathID(r))
	respond(w, out, err)
}

type screenshotMeta struct {
	PageURL  string `json:"page_url"`
	Viewport string `json:"viewport"` // desktop | mobile | tablet | other
	Label    string `json:"label"`    // e.g. homepage hero, mobile nav, contact form
	Note     string `json:"note"`
}

// uploadScreenshot stores an agent-provided image: image_url (server downloads it) or image_base64.
func uploadScreenshot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		screenshotMeta
		ImageURL    string `json:"image_url"`
		ImageBase64 string `json:"image_base64"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageBytes*2)
	if !decode(w, r, &in) {
		return
	}
	var data []byte
	switch {
	case in.ImageBase64 != "":
		b64 := in.ImageBase64
		if i := strings.Index(b64, ","); strings.HasPrefix(b64, "data:") && i > 0 {
			b64 = b64[i+1:]
		}
		var err error
		if data, err = base64.StdEncoding.DecodeString(b64); err != nil {
			fail(w, 400, "image_base64 is not valid base64")
			return
		}
	case in.ImageURL != "":
		if !isHTTPURL(in.ImageURL) {
			fail(w, 400, "image_url must be http(s)")
			return
		}
		var err error
		if data, err = fetchImage(r.Context(), in.ImageURL); err != nil {
			fail(w, 400, "could not fetch image_url: "+err.Error())
			return
		}
	default:
		fail(w, 400, "image_url or image_base64 required")
		return
	}
	if in.PageURL == "" {
		in.PageURL = in.ImageURL
	}
	out, err := storeScreenshot(r.Context(), pathID(r), data, in.screenshotMeta, "agent", actor(r))
	if err != nil {
		screenshotErr(w, err)
		return
	}
	writeJSON(w, 201, out)
}

func screenshotImage(w http.ResponseWriter, r *http.Request) {
	var file, mime string
	if err := db.QueryRow(r.Context(), `SELECT file, mime FROM screenshots WHERE id = $1`, pathID(r)).Scan(&file, &mime); err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, filepath.Join(dataDir, "screenshots", file))
}

func deleteScreenshot(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	tag, err := db.Exec(r.Context(), `DELETE FROM screenshots WHERE id = $1`, pathID(r)) // file kept: content-addressed, may be shared
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	respond(w, map[string]bool{"deleted": true}, err)
}

type badImage struct{ msg string }

func (e badImage) Error() string { return e.msg }

func screenshotErr(w http.ResponseWriter, err error) {
	var bi badImage
	if errors.As(err, &bi) {
		fail(w, 400, bi.msg)
		return
	}
	respond(w, nil, err)
}

// storeScreenshot validates the image, writes it content-addressed, and records it.
func storeScreenshot(ctx context.Context, websiteID int64, data []byte, m screenshotMeta, source, by string) (json.RawMessage, error) {
	mime, w, h, err := sniffImage(data)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	file := hex.EncodeToString(sum[:]) + map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}[mime]
	dir := filepath.Join(dataDir, "screenshots")
	os.MkdirAll(dir, 0o755)
	if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return nil, err
		}
	}
	if m.Viewport == "" {
		m.Viewport = "desktop"
	}
	var id int64
	if err := db.QueryRow(ctx, `INSERT INTO screenshots (website_id, page_url, viewport, label, note, file, mime, width, height, bytes, source, created_by)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''), $6, $7, NULLIF($8,0), NULLIF($9,0), $10, $11, $12) RETURNING id`,
		websiteID, m.PageURL, m.Viewport, truncate(m.Label, 120), truncate(m.Note, 2000), file, mime, w, h, len(data), source, by).Scan(&id); err != nil {
		return nil, err
	}
	return oneJSON(ctx, screenshotSelect+` WHERE s.id = $1`, id)
}

func sniffImage(data []byte) (mime string, w, h int, err error) {
	if len(data) == 0 || len(data) > maxImageBytes {
		return "", 0, 0, badImage{"image must be 1 byte – 10 MB"}
	}
	mime = http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", 0, 0, badImage{"corrupt image: " + err.Error()}
		}
		return mime, cfg.Width, cfg.Height, nil
	case "image/webp":
		return mime, 0, 0, nil
	}
	return "", 0, 0, badImage{"unsupported image type " + mime + " (png, jpeg, webp, gif)"}
}

func fetchImage(ctx context.Context, raw string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", raw, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
}

// ---- SSRF guard: outbound fetches never reach private, loopback or metadata addresses ----

func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || cgnat.Contains(ip)
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func allowPrivate() bool { return os.Getenv("ALLOW_PRIVATE_FETCH") == "1" }

// safeDial checks the resolved address at connect time (defeats DNS rebinding for our own HTTP client).
var safeDial = (&net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
	host, _, _ := net.SplitHostPort(address)
	if ip := net.ParseIP(host); !allowPrivate() && (ip == nil || blockedIP(ip)) {
		return fmt.Errorf("blocked non-public address %s", host)
	}
	return nil
}}).DialContext
