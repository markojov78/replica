package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"replica/internal/apiclient"
	"replica/internal/config"
	"replica/internal/service"
)

func TestServeAuthenticatedSharesFiltersReadableSharesAndCachesToken(t *testing.T) {
	validateCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node_id":                  "node-a",
				"access_token":             "node-token",
				"refresh_token":            "refresh-token",
				"access_token_expires_at":  time.Now().UTC().Add(time.Hour),
				"refresh_token_expires_at": time.Now().UTC().Add(2 * time.Hour),
			})
		case "/node/users/auth/validate":
			validateCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user_id":                 15,
				"status":                  "active",
				"access_token_expires_at": time.Now().UTC().Add(time.Hour),
			})
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	runtime := newShareEndpointRuntime(t, server.URL)
	view := "grid"
	pageSize := 100
	thumbnailSize := 256
	theme := "dark"
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{
			{
				ID:        1,
				ReplicaID: 3,
				Status:    "active",
				Properties: apiclient.ShareProperties{
					View:          &view,
					PageSize:      &pageSize,
					ThumbnailSize: &thumbnailSize,
					Theme:         &theme,
				},
				UserPermissions: []apiclient.UserPermission{{
					UserID:      15,
					Permissions: []string{"read"},
				}},
			},
			{
				ID:        2,
				ReplicaID: 3,
				Status:    "active",
				UserPermissions: []apiclient.UserPermission{{
					UserID:      12,
					Permissions: []string{"read"},
				}},
			},
		},
		map[uint][]apiclient.ReplicaInventoryFile{},
	)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/share/shares", nil)
		req.Header.Set("Authorization", "Bearer user-token")
		rec := httptest.NewRecorder()

		runtime.ServeAuthenticatedShares(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
		}
		var list shareListBody
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("Unmarshal(shares) error = %v", err)
		}
		if list.Page != 1 || list.Count != 20 || list.Total != 1 {
			t.Fatalf("list metadata = page:%d count:%d total:%d, want 1/20/1", list.Page, list.Count, list.Total)
		}
		if len(list.Items) != 1 || list.Items[0].ID != 1 {
			t.Fatalf("shares = %+v, want only share 1", list.Items)
		}
		if list.Items[0].Properties.View == nil || *list.Items[0].Properties.View != view ||
			list.Items[0].Properties.PageSize == nil || *list.Items[0].Properties.PageSize != pageSize ||
			list.Items[0].Properties.ThumbnailSize == nil || *list.Items[0].Properties.ThumbnailSize != thumbnailSize ||
			list.Items[0].Properties.Theme == nil || *list.Items[0].Properties.Theme != theme {
			t.Fatalf("list share properties = %+v, want configured properties", list.Items[0].Properties)
		}
	}
	if validateCalls != 1 {
		t.Fatalf("validateCalls = %d, want 1", validateCalls)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/1", nil)
	req.SetPathValue("id", "1")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"properties":{"view":"grid","page_size":100,"thumbnail_size":256,"theme":"dark","sort":null,"order":null,"fuse_enabled":null}`) {
		t.Fatalf("share detail status = %d body=%s, want properties", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/share/shares?count=101", nil)
	req.Header.Set("Authorization", "Bearer user-token")
	rec = httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(rec, req)
	var list shareListBody
	if rec.Code != http.StatusOK {
		t.Fatalf("count=101 status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(count=101 list) error = %v", err)
	}
	if list.Count != 101 {
		t.Fatalf("count=101 list.Count = %d, want 101", list.Count)
	}
}

func TestServeAuthenticatedSharesUsesCoordinatorListEnvelopeAndFilters(t *testing.T) {
	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{
			{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"},
			{ID: 4, NodeID: "node-a", URI: t.TempDir(), Status: "active"},
		},
		[]apiclient.Share{
			{
				ID:        1,
				ReplicaID: 3,
				Name:      "Vacation",
				Status:    "active",
				UserPermissions: []apiclient.UserPermission{{
					UserID:      15,
					Permissions: []string{"read"},
				}},
			},
			{
				ID:        2,
				ReplicaID: 4,
				Name:      "Vacation",
				Status:    "active",
				UserPermissions: []apiclient.UserPermission{{
					UserID:      15,
					Permissions: []string{"read"},
				}},
			},
		},
		map[uint][]apiclient.ReplicaInventoryFile{},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares?replica_id=4&name=Vacation&page=1&count=1", nil)
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	var list shareListBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(list) error = %v", err)
	}
	if list.Page != 1 || list.Count != 1 || list.Total != 1 {
		t.Fatalf("list metadata = page:%d count:%d total:%d, want 1/1/1", list.Page, list.Count, list.Total)
	}
	if len(list.Items) != 1 || list.Items[0].ID != 2 {
		t.Fatalf("items = %+v, want share 2", list.Items)
	}
	if !strings.Contains(rec.Body.String(), `"properties":{"view":null,"page_size":null,"thumbnail_size":null,"theme":null,"sort":null,"order":null,"fuse_enabled":null}`) {
		t.Fatalf("body = %s, want explicit null property values", rec.Body.String())
	}
}

func TestRuntimeRefreshLocalStateLoadsShareAssignments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node_id":                  "node-a",
				"access_token":             "node-token",
				"refresh_token":            "refresh-token",
				"access_token_expires_at":  time.Now().UTC().Add(time.Hour),
				"refresh_token_expires_at": time.Now().UTC().Add(2 * time.Hour),
			})
		case "/node/replicas":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":           3,
				"inventory_id": 1,
				"node_id":      "node-a",
				"uri":          t.TempDir(),
				"status":       "active",
				"type":         "filesystem",
			}})
		case "/node/replica/3/files":
			_ = json.NewEncoder(w).Encode(map[string]any{"files": []map[string]any{}})
		case "/node/shares":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":           1,
				"inventory_id": 1,
				"replica_id":   3,
				"name":         "Vacation",
				"status":       "active",
				"properties": map[string]any{
					"view":           "grid",
					"page_size":      100,
					"thumbnail_size": 256,
					"theme":          "dark",
				},
				"anonymous_permissions": []string{"read"},
			}})
		case "/node/config":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/node/config/storage-profiles":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	runtime := newShareEndpointRuntime(t, server.URL)
	if err := runtime.refreshLocalState(context.Background()); err != nil {
		t.Fatalf("refreshLocalState() error = %v", err)
	}

	shares := runtime.sharesSnapshot()
	if len(shares) != 1 || shares[0].ID != 1 || shares[0].ReplicaID != 3 {
		t.Fatalf("sharesSnapshot() = %+v, want loaded share assignment", shares)
	}
	if shares[0].Properties.Theme == nil || *shares[0].Properties.Theme != "dark" {
		t.Fatalf("sharesSnapshot()[0].Properties = %+v, want loaded properties", shares[0].Properties)
	}
}

func TestServeAuthenticatedShareWithoutReadPermissionReturnsForbidden(t *testing.T) {
	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:        1,
			ReplicaID: 3,
			Status:    "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      12,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/1", nil)
	req.SetPathValue("id", "1")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusForbidden)
	}
}

func TestServePublicShareRequiresAnonymousRead(t *testing.T) {
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"update"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link", nil)
	req.SetPathValue("link_hash", "public-link")
	rec := httptest.NewRecorder()

	runtime.ServePublicShares(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusForbidden)
	}

	runtime.shares[0].AnonymousPermissions = []string{"read"}
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
}

func TestServeShareFilesListsOnlySynchronizedActiveFilesAndStreamsLocalContent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ready.txt"), []byte("ready"), 0o600); err != nil {
		t.Fatalf("WriteFile(ready) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "second.txt"), []byte("second"), 0o600); err != nil {
		t.Fatalf("WriteFile(second) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "pending.txt"), []byte("pending"), 0o600); err != nil {
		t.Fatalf("WriteFile(pending) error = %v", err)
	}

	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, RelativeURI: "ready.txt", Size: 5, InventoryStatus: "active", ReplicaStatus: "synchronized"},
				{FileID: 11, ReplicaID: 3, RelativeURI: "second.txt", Size: 6, InventoryStatus: "active", ReplicaStatus: "synchronized"},
				{FileID: 12, ReplicaID: 3, RelativeURI: "pending.txt", Size: 7, InventoryStatus: "active", ReplicaStatus: "pending"},
				{FileID: 13, ReplicaID: 3, RelativeURI: "deleted.txt", InventoryStatus: "deleted", ReplicaStatus: "synchronized"},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link/files?page=2&count=1", nil)
	req.SetPathValue("link_hash", "public-link")
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	var list shareFileListBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(files) error = %v", err)
	}
	if list.Page != 2 || list.Count != 1 || list.Total != 2 {
		t.Fatalf("file list metadata = page:%d count:%d total:%d, want 2/1/2", list.Page, list.Count, list.Total)
	}
	if len(list.Items) != 1 || list.Items[0].RelativeURI != "second.txt" {
		t.Fatalf("file list items = %+v, want second.txt page", list.Items)
	}
	if strings.Contains(rec.Body.String(), "pending.txt") || strings.Contains(rec.Body.String(), "deleted.txt") || strings.Contains(rec.Body.String(), `"files"`) {
		t.Fatalf("file list body = %s, want paginated items without unavailable files", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "ready" {
		t.Fatalf("status/body = %d/%q, want 200/ready", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/12/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "12")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}
}

func TestServeAuthenticatedShareFilesAppliesDocumentedFiltersAndSorting(t *testing.T) {
	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	created := time.Date(2026, 3, 17, 10, 30, 0, 0, time.UTC)
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:          4,
			InventoryID: 1,
			ReplicaID:   3,
			Status:      "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 30, ReplicaID: 3, InventoryID: 1, RelativeURI: "album/PhotoB.jpg", Size: 50, InventoryStatus: "active", ReplicaStatus: "synchronized", Created: created.Add(2 * time.Hour), Modified: created.Add(2 * time.Hour)},
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "other-album/photoA.png", Size: 20, InventoryStatus: "active", ReplicaStatus: "synchronized", Created: created, Modified: created},
				{FileID: 20, ReplicaID: 3, InventoryID: 1, RelativeURI: "docs/photo.txt", Size: 20, InventoryStatus: "active", ReplicaStatus: "synchronized", Created: created.Add(time.Hour), Modified: created.Add(time.Hour)},
				{FileID: 40, ReplicaID: 3, InventoryID: 1, RelativeURI: "album/note.txt", Size: 10, InventoryStatus: "active", ReplicaStatus: "synchronized", Created: created.Add(3 * time.Hour), Modified: created.Add(3 * time.Hour)},
				{FileID: 50, ReplicaID: 3, InventoryID: 2, RelativeURI: "album/photo-leak.jpg", Size: 90, InventoryStatus: "active", ReplicaStatus: "synchronized", Created: created.Add(4 * time.Hour), Modified: created.Add(4 * time.Hour)},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/4/files?name=PHOTO&path=album&sort=size&order=desc&page=1&count=1", nil)
	req.SetPathValue("id", "4")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	var list shareFileListBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(files) error = %v", err)
	}
	if list.Page != 1 || list.Count != 1 || list.Total != 2 {
		t.Fatalf("file list metadata = page:%d count:%d total:%d, want 1/1/2", list.Page, list.Count, list.Total)
	}
	if len(list.Items) != 1 || list.Items[0].FileID != 30 {
		t.Fatalf("file list items = %+v, want largest matching file first", list.Items)
	}
	if strings.Contains(rec.Body.String(), "docs/photo.txt") || strings.Contains(rec.Body.String(), "note.txt") || strings.Contains(rec.Body.String(), "photo-leak.jpg") {
		t.Fatalf("file list body = %s, want name/path filtered files from share inventory only", rec.Body.String())
	}
}

func TestServePublicShareFilesAppliesStableSortingAndValidatesQuery(t *testing.T) {
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 30, ReplicaID: 3, InventoryID: 1, RelativeURI: "z/photo2.jpg", Size: 20, InventoryStatus: "active", ReplicaStatus: "synchronized"},
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "a/photo1.jpg", Size: 20, InventoryStatus: "active", ReplicaStatus: "synchronized"},
				{FileID: 20, ReplicaID: 3, InventoryID: 1, RelativeURI: "m/photo3.jpg", Size: 30, InventoryStatus: "active", ReplicaStatus: "synchronized"},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link/files", nil)
	req.SetPathValue("link_hash", "public-link")
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	var list shareFileListBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(files) error = %v", err)
	}
	if len(list.Items) != 3 || list.Items[0].FileID != 10 || list.Items[1].FileID != 20 || list.Items[2].FileID != 30 {
		t.Fatalf("file list items = %+v, want default id asc sort", list.Items)
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files?sort=size&order=asc", nil)
	req.SetPathValue("link_hash", "public-link")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	list = shareFileListBody{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(files) error = %v", err)
	}
	if len(list.Items) != 3 || list.Items[0].FileID != 30 || list.Items[1].FileID != 10 || list.Items[2].FileID != 20 {
		t.Fatalf("file list items = %+v, want stable size sort preserving ties", list.Items)
	}

	for _, target := range []string{
		"/s/public-link/files?sort=relative_uri",
		"/s/public-link/files?order=up",
		"/s/public-link/files?page=0",
		"/s/public-link/files?page=-1",
		"/s/public-link/files?count=0",
		"/s/public-link/files?count=-1",
		"/s/public-link/files?count=bad",
	} {
		req = httptest.NewRequest(http.MethodGet, target, nil)
		req.SetPathValue("link_hash", "public-link")
		rec = httptest.NewRecorder()
		runtime.ServePublicShares(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body=%s, want %d", target, rec.Code, rec.Body.String(), http.StatusBadRequest)
		}
	}
}

func TestServeAuthenticatedShareFileContentFollowsDocumentedResponse(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("WriteFile(photo) error = %v", err)
	}

	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:          4,
			InventoryID: 1,
			ReplicaID:   3,
			Status:      "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{
					FileID:           41,
					ReplicaID:        3,
					InventoryID:      1,
					RelativeURI:      "album/photo.jpg",
					Size:             10,
					InventoryStatus:  "active",
					InventoryVersion: 24,
					ReplicaStatus:    "synchronized",
					ReplicaVersion:   24,
				},
			},
		},
	)
	if err := os.MkdirAll(filepath.Join(root, "album"), 0o700); err != nil {
		t.Fatalf("MkdirAll(album) error = %v", err)
	}
	if err := os.Rename(filepath.Join(root, "photo.jpg"), filepath.Join(root, "album", "photo.jpg")); err != nil {
		t.Fatalf("Rename(photo) error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/4/files/41/content", nil)
	req.SetPathValue("id", "4")
	req.SetPathValue("file_id", "41")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "0123456789" {
		t.Fatalf("status/body = %d/%q, want 200/full content", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("Content-Type = %q, want image/jpeg", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Content-Length") != "10" {
		t.Fatalf("Content-Length = %q, want 10", rec.Header().Get("Content-Length"))
	}
	if rec.Header().Get("ETag") != `"file-41-v24"` {
		t.Fatalf("ETag = %q, want file/version ETag", rec.Header().Get("ETag"))
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=0, must-revalidate" {
		t.Fatalf("Cache-Control = %q, want private revalidation", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Content-Disposition") != `inline; filename="photo.jpg"` {
		t.Fatalf("Content-Disposition = %q, want inline filename", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges = %q, want bytes", rec.Header().Get("Accept-Ranges"))
	}
	for _, test := range []struct {
		query, rangeHeader, disposition, body string
		status                                int
	}{
		{"?download=false", "", "inline", "0123456789", http.StatusOK},
		{"?download=true", "", "attachment", "0123456789", http.StatusOK},
		{"?download=true", "bytes=2-5", "attachment", "2345", http.StatusPartialContent},
		{"?download=false", "bytes=2-5", "inline", "2345", http.StatusPartialContent},
		{"?download=", "", "", "", http.StatusBadRequest},
		{"?download", "", "", "", http.StatusBadRequest},
		{"?download=TRUE", "", "", "", http.StatusBadRequest},
		{"?download=1", "", "", "", http.StatusBadRequest},
		{"?download=0", "", "", "", http.StatusBadRequest},
		{"?download=yes", "", "", "", http.StatusBadRequest},
		{"?download=%20true", "", "", "", http.StatusBadRequest},
		{"?download=%zz", "", "", "", http.StatusBadRequest},
		{"?download=true&download=false", "", "", "", http.StatusBadRequest},
		{"?download=true&download=true", "", "", "", http.StatusBadRequest},
	} {
		t.Run(test.query+test.rangeHeader, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/share/shares/4/files/41/content"+test.query, nil)
			req.SetPathValue("id", "4")
			req.SetPathValue("file_id", "41")
			req.Header.Set("Authorization", "Bearer user-token")
			req.Header.Set("Range", test.rangeHeader)
			rec := httptest.NewRecorder()
			runtime.ServeAuthenticatedShares(rec, req)
			if rec.Code != test.status {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, test.status, rec.Body.String())
			}
			if test.status == http.StatusBadRequest {
				return
			}
			if rec.Body.String() != test.body || rec.Header().Get("Content-Disposition") != test.disposition+`; filename="photo.jpg"` {
				t.Fatalf("body/disposition = %q / %q", rec.Body.String(), rec.Header().Get("Content-Disposition"))
			}
			for _, header := range []string{"ETag", "Cache-Control", "Content-Type", "Accept-Ranges"} {
				if rec.Header().Get(header) != map[string]string{"ETag": `"file-41-v24"`, "Cache-Control": "private, max-age=0, must-revalidate", "Content-Type": "image/jpeg", "Accept-Ranges": "bytes"}[header] {
					t.Fatalf("unexpected %s: %q", header, rec.Header().Get(header))
				}
			}
		})
	}

}

func TestServeUserShareFileContentMatchesAuthenticatedAPIContent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "document.pdf"), []byte("%PDF-data"), 0o600); err != nil {
		t.Fatalf("WriteFile(document) error = %v", err)
	}

	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:          4,
			InventoryID: 1,
			ReplicaID:   3,
			Status:      "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 41, ReplicaID: 3, InventoryID: 1, RelativeURI: "document.pdf", Size: 9, InventoryStatus: "active", InventoryVersion: 24, ReplicaStatus: "synchronized", ReplicaVersion: 24},
			},
		},
	)

	apiReq := httptest.NewRequest(http.MethodGet, "/api/share/shares/4/files/41/content", nil)
	apiReq.SetPathValue("id", "4")
	apiReq.SetPathValue("file_id", "41")
	apiReq.Header.Set("Authorization", "Bearer user-token")
	apiRec := httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(apiRec, apiReq)

	uiReq := httptest.NewRequest(http.MethodGet, "/share/shares/4/files/41/content?download=true", nil)
	uiReq.SetPathValue("id", "4")
	uiReq.SetPathValue("file_id", "41")
	uiRec := httptest.NewRecorder()
	runtime.ServeUserShareFileContent(uiRec, uiReq, 15, 4, 41)

	if uiRec.Code != apiRec.Code || uiRec.Body.String() != apiRec.Body.String() {
		t.Fatalf("UI content status/body = %d/%q, API = %d/%q", uiRec.Code, uiRec.Body.String(), apiRec.Code, apiRec.Body.String())
	}
	for _, header := range []string{"Content-Type", "Content-Length", "Content-Disposition", "ETag", "Cache-Control", "Accept-Ranges"} {
		if uiRec.Header().Get(header) != apiRec.Header().Get(header) {
			t.Fatalf("%s UI = %q, API = %q", header, uiRec.Header().Get(header), apiRec.Header().Get(header))
		}
	}

	forbiddenRec := httptest.NewRecorder()
	runtime.ServeUserShareFileContent(forbiddenRec, uiReq, 99, 4, 41)
	if forbiddenRec.Code != http.StatusForbidden {
		t.Fatalf("missing read permission status = %d body=%s, want %d", forbiddenRec.Code, forbiddenRec.Body.String(), http.StatusForbidden)
	}
}

func TestServePublicShareFileContentRangeAndErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "video.mp4"), []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("WriteFile(video) error = %v", err)
	}
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "video.mp4", Size: 10, InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "synchronized", ReplicaVersion: 4},
				{FileID: 11, ReplicaID: 3, InventoryID: 2, RelativeURI: "other.txt", Size: 5, InventoryStatus: "active", InventoryVersion: 1, ReplicaStatus: "synchronized", ReplicaVersion: 1},
				{FileID: 12, ReplicaID: 3, InventoryID: 1, RelativeURI: "pending.txt", Size: 5, InventoryStatus: "active", InventoryVersion: 2, ReplicaStatus: "pending", ReplicaVersion: 1},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/content?download=true", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Range", "bytes=2-5")
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" {
		t.Fatalf("range status/body = %d/%q, want 206/2345", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Disposition") != `attachment; filename="video.mp4"` {
		t.Fatalf("download disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("Content-Range = %q, want bytes 2-5/10", rec.Header().Get("Content-Range"))
	}
	if rec.Header().Get("ETag") != `"file-10-v4"` {
		t.Fatalf("range ETag = %q, want file/version ETag", rec.Header().Get("ETag"))
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Range", "bytes=bad")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed range status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusBadRequest)
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Range", "bytes=20-30")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable range status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusRequestedRangeNotSatisfiable)
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/11/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "11")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("different inventory status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusNotFound)
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/12/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "12")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("unsynchronized status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}
}

func TestServePublicShareFileContentRequiresAnonymousReadPermission(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "public.txt"), []byte("public"), 0o600); err != nil {
		t.Fatalf("WriteFile(public) error = %v", err)
	}
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"update"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "public.txt", Size: 6, InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "synchronized", ReplicaVersion: 4},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/w/public-link/files/10/content", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec := httptest.NewRecorder()
	runtime.ServePublicShareFileContent(rec, req, "public-link", 10)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing anonymous read status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusForbidden)
	}

	runtime.shares[0].AnonymousPermissions = []string{"read"}
	rec = httptest.NewRecorder()
	runtime.ServePublicShareFileContent(rec, req, "public-link", 10)
	if rec.Code != http.StatusOK || rec.Body.String() != "public" {
		t.Fatalf("anonymous read status/body = %d/%q, want 200/public", rec.Code, rec.Body.String())
	}
}

func TestServeAuthenticatedShareFileThumbnailStreamsGeneratedLocalImage(t *testing.T) {
	root := t.TempDir()
	writeSharePNG(t, filepath.Join(root, "photo.png"), 64, 32)

	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:          1,
			InventoryID: 1,
			ReplicaID:   3,
			Status:      "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{
					FileID:           10,
					ReplicaID:        3,
					InventoryID:      1,
					RelativeURI:      "photo.png",
					Size:             1024,
					InventoryStatus:  "active",
					InventoryVersion: 4,
					ReplicaStatus:    "synchronized",
					ReplicaVersion:   4,
				},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/1/files/10/thumbnail?size=256", nil)
	req.SetPathValue("id", "1")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	if rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("Content-Type = %q, want image/jpeg", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want immutable public cache", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("ETag") != `"file-10-v4-s256"` {
		t.Fatalf("ETag = %q, want file/version/size ETag", rec.Header().Get("ETag"))
	}
	img, err := jpeg.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("jpeg.Decode(response) error = %v", err)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 32 {
		t.Fatalf("thumbnail size = %dx%d, want no upscale 64x32", img.Bounds().Dx(), img.Bounds().Dy())
	}
}

func TestServePublicShareFileThumbnailReturnsGenericSVG(t *testing.T) {
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{
					FileID:           10,
					ReplicaID:        3,
					InventoryID:      1,
					RelativeURI:      "document.pdf",
					Size:             100,
					InventoryStatus:  "active",
					InventoryVersion: 4,
					ReplicaStatus:    "synchronized",
					ReplicaVersion:   4,
				},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/thumbnail", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec := httptest.NewRecorder()

	runtime.ServePublicShares(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	if rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("Content-Type = %q, want image/svg+xml", rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), "PDF") {
		t.Fatalf("body = %s, want PDF generic thumbnail", rec.Body.String())
	}
}

func TestServeShareFileThumbnailErrors(t *testing.T) {
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "photo.png", InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "synchronized", ReplicaVersion: 4},
				{FileID: 11, ReplicaID: 3, InventoryID: 1, RelativeURI: "pending.png", InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "pending", ReplicaVersion: 3},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/s/public-link/files/10/thumbnail?size=999", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid size status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusBadRequest)
	}

	req = httptest.NewRequest(http.MethodGet, "/s/public-link/files/11/thumbnail", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "11")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("unsynchronized status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}
}

func TestServeAuthenticatedShareFilesUsesCoordinatorListEnvelope(t *testing.T) {
	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}},
		[]apiclient.Share{{
			ID:        1,
			ReplicaID: 3,
			Status:    "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, RelativeURI: "a.txt", InventoryStatus: "active", ReplicaStatus: "synchronized"},
				{FileID: 11, ReplicaID: 3, RelativeURI: "b.txt", InventoryStatus: "active", ReplicaStatus: "synchronized"},
			},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/share/shares/1/files?page=1&count=1", nil)
	req.SetPathValue("id", "1")
	req.Header.Set("Authorization", "Bearer user-token")
	rec := httptest.NewRecorder()

	runtime.ServeAuthenticatedShares(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
	}
	var list shareFileListBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("Unmarshal(files) error = %v", err)
	}
	if list.Page != 1 || list.Count != 1 || list.Total != 2 {
		t.Fatalf("file list metadata = page:%d count:%d total:%d, want 1/1/2", list.Page, list.Count, list.Total)
	}
	if len(list.Items) != 1 || list.Items[0].RelativeURI != "a.txt" {
		t.Fatalf("file list items = %+v, want first file", list.Items)
	}
	if strings.Contains(rec.Body.String(), `"files"`) {
		t.Fatalf("file list body = %s, want items envelope", rec.Body.String())
	}
}

func TestServeAuthenticatedShareWriteEndpoints(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "existing.txt"), []byte("old"), 0o600); err != nil {
		t.Fatalf("WriteFile(existing) error = %v", err)
	}

	runtime := newShareEndpointRuntime(t, validationServer(t, 15, http.StatusOK))
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, InventoryType: "folder", NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:          1,
			InventoryID: 1,
			ReplicaID:   3,
			Status:      "active",
			UserPermissions: []apiclient.UserPermission{{
				UserID:      15,
				Permissions: []string{"read", "create", "update", "delete"},
			}},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{
					FileID:           10,
					ReplicaID:        3,
					InventoryID:      1,
					RelativeURI:      "existing.txt",
					InventoryStatus:  "active",
					InventoryVersion: 4,
					ReplicaStatus:    "synchronized",
					ReplicaVersion:   4,
				},
			},
		},
	)

	body, contentType := multipartShareUpload(t, "nested/new.txt", "new content")
	req := httptest.NewRequest(http.MethodPost, "/api/share/shares/1/files", body)
	req.SetPathValue("id", "1")
	req.Header.Set("Authorization", "Bearer user-token")
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusAccepted)
	}
	if got, err := os.ReadFile(filepath.Join(root, "nested", "new.txt")); err != nil || string(got) != "new content" {
		t.Fatalf("created file = %q, err=%v, want new content", string(got), err)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/share/shares/1/files/10/content", strings.NewReader("updated"))
	req.SetPathValue("id", "1")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Authorization", "Bearer user-token")
	req.Header.Set("If-Match", `"4"`)
	rec = httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("update status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusAccepted)
	}
	if got, err := os.ReadFile(filepath.Join(root, "existing.txt")); err != nil || string(got) != "updated" {
		t.Fatalf("updated file = %q, err=%v, want updated", string(got), err)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/share/shares/1/files/10", nil)
	req.SetPathValue("id", "1")
	req.SetPathValue("file_id", "10")
	req.Header.Set("Authorization", "Bearer user-token")
	req.Header.Set("If-Match", `"4"`)
	rec = httptest.NewRecorder()
	runtime.ServeAuthenticatedShares(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusNoContent)
	}
	if _, err := os.Stat(filepath.Join(root, "existing.txt")); !os.IsNotExist(err) {
		t.Fatalf("deleted file stat err = %v, want not exist", err)
	}
}

func TestServePublicShareWriteEndpoints(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "public.txt"), []byte("old"), 0o600); err != nil {
		t.Fatalf("WriteFile(public) error = %v", err)
	}
	linkHash := "public-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{{ID: 3, InventoryID: 1, InventoryType: "folder", NodeID: "node-a", URI: root, Status: "active"}},
		[]apiclient.Share{{
			ID:                   1,
			InventoryID:          1,
			ReplicaID:            3,
			Status:               "active",
			LinkHash:             &linkHash,
			AnonymousPermissions: []string{"read", "create", "update", "delete"},
		}},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{
					FileID:           10,
					ReplicaID:        3,
					InventoryID:      1,
					RelativeURI:      "public.txt",
					InventoryStatus:  "active",
					InventoryVersion: 4,
					ReplicaStatus:    "synchronized",
					ReplicaVersion:   4,
				},
			},
		},
	)

	body, contentType := multipartShareUpload(t, "upload.txt", "upload")
	req := httptest.NewRequest(http.MethodPost, "/s/public-link/files", body)
	req.SetPathValue("link_hash", "public-link")
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("public create status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusAccepted)
	}
	if got, err := os.ReadFile(filepath.Join(root, "upload.txt")); err != nil || string(got) != "upload" {
		t.Fatalf("public created file = %q, err=%v, want upload", string(got), err)
	}

	req = httptest.NewRequest(http.MethodPut, "/s/public-link/files/10/content", strings.NewReader("updated"))
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("If-Match", `"4"`)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("public update status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusAccepted)
	}

	req = httptest.NewRequest(http.MethodDelete, "/s/public-link/files/10", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("If-Match", `"4"`)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("public delete status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusNoContent)
	}
}

func TestServeShareWriteEndpointErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "existing.txt"), []byte("old"), 0o600); err != nil {
		t.Fatalf("WriteFile(existing) error = %v", err)
	}
	linkHash := "public-link"
	folderLinkHash := "folder-link"
	runtime := newShareEndpointRuntime(t, "http://coordinator")
	runtime.setLocalState(
		[]apiclient.Replica{
			{ID: 3, InventoryID: 1, InventoryType: "file", NodeID: "node-a", URI: root, Status: "active"},
			{ID: 4, InventoryID: 2, InventoryType: "folder", NodeID: "node-a", URI: root, Status: "active"},
		},
		[]apiclient.Share{
			{
				ID:                   1,
				InventoryID:          1,
				ReplicaID:            3,
				Status:               "active",
				LinkHash:             &linkHash,
				AnonymousPermissions: []string{"read"},
			},
			{
				ID:                   2,
				InventoryID:          2,
				ReplicaID:            4,
				Status:               "active",
				LinkHash:             &folderLinkHash,
				AnonymousPermissions: []string{"read", "create"},
			},
		},
		map[uint][]apiclient.ReplicaInventoryFile{
			3: {
				{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "existing.txt", InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "synchronized", ReplicaVersion: 4},
				{FileID: 11, ReplicaID: 3, InventoryID: 1, RelativeURI: "pending.txt", InventoryStatus: "active", InventoryVersion: 5, ReplicaStatus: "pending", ReplicaVersion: 4},
			},
			4: {
				{FileID: 20, ReplicaID: 4, InventoryID: 2, RelativeURI: "folder.txt", InventoryStatus: "active", InventoryVersion: 7, ReplicaStatus: "synchronized", ReplicaVersion: 7},
			},
		},
	)

	body, contentType := multipartShareUpload(t, "new.txt", "new")
	req := httptest.NewRequest(http.MethodPost, "/s/public-link/files", body)
	req.SetPathValue("link_hash", "public-link")
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing create status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusForbidden)
	}

	runtime.shares[0].AnonymousPermissions = []string{"read", "create"}
	body, contentType = multipartShareUpload(t, "new.txt", "new")
	req = httptest.NewRequest(http.MethodPost, "/s/public-link/files", body)
	req.SetPathValue("link_hash", "public-link")
	req.Header.Set("Content-Type", contentType)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("file inventory create status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}

	body, contentType = multipartShareUpload(t, "folder.txt", "new")
	req = httptest.NewRequest(http.MethodPost, "/s/folder-link/files", body)
	req.SetPathValue("link_hash", "folder-link")
	req.Header.Set("Content-Type", contentType)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}

	body, contentType = multipartShareUpload(t, "../escape.txt", "new")
	req = httptest.NewRequest(http.MethodPost, "/s/folder-link/files", body)
	req.SetPathValue("link_hash", "folder-link")
	req.Header.Set("Content-Type", contentType)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid relative uri status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusBadRequest)
	}

	req = httptest.NewRequest(http.MethodPut, "/s/public-link/files/10/content", strings.NewReader("updated"))
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing update permission status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusForbidden)
	}

	runtime.shares[0].AnonymousPermissions = []string{"read", "update", "delete"}
	req = httptest.NewRequest(http.MethodPut, "/s/public-link/files/10/content", strings.NewReader("updated"))
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing If-Match status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusPreconditionRequired)
	}

	req = httptest.NewRequest(http.MethodPut, "/s/public-link/files/10/content", strings.NewReader("updated"))
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("If-Match", "4")
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed If-Match status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusBadRequest)
	}

	req = httptest.NewRequest(http.MethodDelete, "/s/public-link/files/10", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "10")
	req.Header.Set("If-Match", `"3"`)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("version conflict status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}

	req = httptest.NewRequest(http.MethodDelete, "/s/public-link/files/11", nil)
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "11")
	req.Header.Set("If-Match", `"5"`)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("unsynchronized status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusConflict)
	}

	req = httptest.NewRequest(http.MethodPut, "/s/public-link/files/20/content", strings.NewReader("updated"))
	req.SetPathValue("link_hash", "public-link")
	req.SetPathValue("file_id", "20")
	req.Header.Set("If-Match", `"7"`)
	rec = httptest.NewRecorder()
	runtime.ServePublicShares(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("different inventory status = %d body=%s, want %d", rec.Code, rec.Body.String(), http.StatusNotFound)
	}
}

func multipartShareUpload(t *testing.T, relativeURI string, content string) (*bytes.Buffer, string) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("relative_uri", relativeURI); err != nil {
		t.Fatalf("WriteField(relative_uri) error = %v", err)
	}
	part, err := writer.CreateFormFile("file", "upload")
	if err != nil {
		t.Fatalf("CreateFormFile(file) error = %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("Write(file) error = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(multipart) error = %v", err)
	}
	return body, writer.FormDataContentType()
}

func newShareEndpointRuntime(t *testing.T, coordinatorURL string) *Runtime {
	t.Helper()
	runtime, err := NewRuntime(config.Config{
		App: config.AppConfig{
			NodeID:            "node-a",
			NodeAddress:       "http://node-a",
			CoordinatorURL:    coordinatorURL,
			HeartbeatInterval: time.Minute,
		},
		Auth: config.AuthConfig{
			NodeSecret:                 "secret",
			ShareAPITokenCacheDuration: 5 * time.Minute,
		},
		Sharing: config.SharingConfig{
			ThumbnailSizes:             []int{128, 256},
			ThumbnailDefaultSize:       128,
			ThumbnailsGenerateForVideo: false,
			FfmpegPath:                 "ffmpeg",
			ThumbnailStorage:           t.TempDir(),
			ThumbnailStorageLimitMB:    500,
		},
	})
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	return runtime
}

func writeSharePNG(t *testing.T, path string, width int, height int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 180, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create(png) error = %v", err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatalf("png.Encode() error = %v", err)
	}
}

func validationServer(t *testing.T, userID uint, validateStatus int) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node_id":                  "node-a",
				"access_token":             "node-token",
				"refresh_token":            "refresh-token",
				"access_token_expires_at":  time.Now().UTC().Add(time.Hour),
				"refresh_token_expires_at": time.Now().UTC().Add(2 * time.Hour),
			})
		case "/node/users/auth/validate":
			if validateStatus != http.StatusOK {
				w.WriteHeader(validateStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user_id":                 userID,
				"status":                  "active",
				"access_token_expires_at": time.Now().UTC().Add(time.Hour),
			})
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// Apply cache pressure while the HTTP handler is still streaming, optionally
// simulating a client disconnect. The file must survive until the handler exits.
type thumbnailPressureWriter struct {
	*httptest.ResponseRecorder
	beforeWrite func()
	fail        bool
}

func (w *thumbnailPressureWriter) Write(p []byte) (int, error) {
	w.beforeWrite()
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}

func TestThumbnailHandlerReleasesProtectionAfterStreaming(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("write_failure=%t", fail), func(t *testing.T) {
			runtime := newShareEndpointRuntime(t, "http://coordinator")
			replica := apiclient.Replica{ID: 3, NodeID: "node-a", URI: t.TempDir(), Status: "active"}
			runtime.setLocalState([]apiclient.Replica{replica}, nil, map[uint][]apiclient.ReplicaInventoryFile{
				3: {{FileID: 10, ReplicaID: 3, InventoryID: 1, RelativeURI: "document.pdf",
					InventoryStatus: "active", InventoryVersion: 4, ReplicaStatus: "synchronized", ReplicaVersion: 4}},
			})
			path := filepath.Join(runtime.cfg.Sharing.ThumbnailStorage, "10_4_128.svg")
			if err := os.WriteFile(path, make([]byte, 1_000_001), 0o600); err != nil {
				t.Fatal(err)
			}
			writes := 0
			writer := &thumbnailPressureWriter{ResponseRecorder: httptest.NewRecorder(), fail: fail}
			writer.beforeWrite = func() {
				writes++
				cfg := runtime.cfg
				cfg.Sharing.ThumbnailStorageLimitMB = 1
				if err := service.NewThumbnailService(cfg).Validate(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("evicted during response: %v", err)
				}
			}
			runtime.serveShareFileThumbnail(writer, httptest.NewRequest(http.MethodGet, "/thumbnail", nil), apiclient.Share{ID: 1, ReplicaID: 3, InventoryID: 1}, replica, 10)
			if writes == 0 || writer.Code != http.StatusOK {
				t.Fatalf("thumbnail not streamed: writes=%d status=%d", writes, writer.Code)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("handler did not release cache reference: %v", err)
			}
		})
	}
}

func TestThumbnailFailureLogCategories(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	for _, tc := range []struct {
		cause  error
		cancel bool
		want   string
	}{
		{service.ErrThumbnailImageGeneration, false, "image_decode"},
		{service.ErrThumbnailSourceRead, false, "source_read"},
		{service.ErrThumbnailMemoryPressure, false, "memory_pressure"},
		{service.ErrThumbnailStorage, false, "cache_io"},
		{context.Canceled, false, "request_canceled"},
		{service.ErrThumbnailImageGeneration, true, "request_canceled"},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		if tc.cancel {
			cancel()
		}
		output.Reset()
		err := fmt.Errorf("%w: remote URL /s/secret-link", tc.cause)
		logThumbnailFailure(ctx, 286, "generation", err)
		cancel()
		if !strings.Contains(output.String(), "file_id=286 category="+tc.want) || strings.Contains(output.String(), "secret-link") {
			t.Fatalf("unexpected thumbnail diagnostic %q", output.String())
		}
	}
}
