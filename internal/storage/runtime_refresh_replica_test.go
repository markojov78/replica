package storage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"replica/internal/apiclient"
	"replica/internal/config"
)

type scopedRefreshCoordinator struct {
	mu             sync.Mutex
	replicas       []map[string]any
	shares         []map[string]any
	files          map[string][]map[string]any
	fileRequests   []string
	completedIDs   []string
	unexpectedPath []string
}

func (c *scopedRefreshCoordinator) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case r.URL.Path == "/node/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node_id":                  "node-a",
				"access_token":             "access-token",
				"refresh_token":            "refresh-token",
				"access_token_expires_at":  time.Now().UTC().Add(time.Hour),
				"refresh_token_expires_at": time.Now().UTC().Add(2 * time.Hour),
			})
		case r.URL.Path == "/node/replicas":
			_ = json.NewEncoder(w).Encode(c.replicas)
		case r.URL.Path == "/node/shares":
			_ = json.NewEncoder(w).Encode(c.shares)
		case r.URL.Path == "/node/config", r.URL.Path == "/node/config/storage-profiles":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.HasPrefix(r.URL.Path, "/node/replica/") && strings.HasSuffix(r.URL.Path, "/files"):
			c.fileRequests = append(c.fileRequests, r.URL.Path)
			files := c.files[r.URL.Path]
			if files == nil {
				files = []map[string]any{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
		case strings.HasPrefix(r.URL.Path, "/node/commands/"):
			id := strings.TrimPrefix(r.URL.Path, "/node/commands/")
			c.completedIDs = append(c.completedIDs, id)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         120,
				"node_id":    "node-a",
				"type":       "refresh_state",
				"status":     "completed",
				"payload":    map[string]any{},
				"created_at": "2026-06-14T08:03:42Z",
				"updated_at": "2026-06-14T08:03:43Z",
			})
		default:
			c.unexpectedPath = append(c.unexpectedPath, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}
}

func newScopedRefreshRuntime(t *testing.T, coordinator *scopedRefreshCoordinator) *Runtime {
	t.Helper()
	server := httptest.NewServer(coordinator.handler(t))
	t.Cleanup(server.Close)
	runtime, err := NewRuntime(config.Config{
		App: config.AppConfig{
			NodeID:            "node-a",
			CoordinatorURL:    server.URL,
			NodeAddress:       "http://node-a:8081",
			HeartbeatInterval: time.Hour,
		},
		Auth: config.AuthConfig{NodeSecret: "node-secret"},
	})
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	runtime.setLocalState(
		[]apiclient.Replica{
			{ID: 1, InventoryID: 3, NodeID: "node-a", URI: "/one", Status: "active", Type: "filesystem"},
			{ID: 2, InventoryID: 3, NodeID: "node-a", URI: "/two", Status: "active", Type: "filesystem"},
		},
		[]apiclient.Share{
			{ID: 10, ReplicaID: 1, Name: "one-old", Status: "active"},
			{ID: 20, ReplicaID: 2, Name: "two-old", Status: "active"},
			{ID: 11, ReplicaID: 1, Name: "one-removed", Status: "active"},
		},
		map[uint][]apiclient.ReplicaInventoryFile{
			1: {{FileID: 100, RelativeURI: "a.jpg"}},
			2: {{FileID: 200, RelativeURI: "b.jpg"}},
		},
	)
	return runtime
}

func refreshStateCommand(payload string) apiclient.Command {
	return apiclient.Command{ID: 120, NodeID: "node-a", Type: "refresh_state", Status: "pending", Payload: json.RawMessage(payload)}
}

func TestRuntimeScopedRefreshStateUpdatesOnlyTargetReplica(t *testing.T) {
	coordinator := &scopedRefreshCoordinator{
		replicas: []map[string]any{
			{"id": 1, "inventory_id": 3, "node_id": "node-a", "uri": "/one", "status": "active", "type": "filesystem"},
			{"id": 2, "inventory_id": 3, "node_id": "node-a", "uri": "/two-changed", "status": "active", "type": "filesystem"},
		},
		shares: []map[string]any{
			{"id": 20, "replica_id": 2, "name": "two-new", "status": "active"},
			{"id": 10, "replica_id": 1, "name": "one-new", "status": "active"},
			{"id": 12, "replica_id": 1, "name": "one-added", "status": "active"},
		},
		files: map[string][]map[string]any{
			"/node/replica/1/files": {{"file_id": 100, "relative_uri": "a.jpg", "metadata": map[string]string{"capture_time": "2024-05-01T10:20:30"}}},
		},
	}
	runtime := newScopedRefreshRuntime(t, coordinator)
	cancelCalls := 0
	runtime.watchers[1] = &runningReplicaWatcher{cancel: func() { cancelCalls++ }}

	if ok := runtime.handleCommand(context.Background(), refreshStateCommand(`{"replica_id":1}`)); !ok {
		t.Fatal("handleCommand() = false, want true")
	}
	if len(coordinator.unexpectedPath) != 0 {
		t.Fatalf("unexpected coordinator requests %v", coordinator.unexpectedPath)
	}
	if len(coordinator.completedIDs) != 1 {
		t.Fatalf("completed commands = %v, want one", coordinator.completedIDs)
	}
	if len(coordinator.fileRequests) != 1 || coordinator.fileRequests[0] != "/node/replica/1/files" {
		t.Fatalf("file list requests = %v, want only replica 1", coordinator.fileRequests)
	}
	files := runtime.replicaFilesSnapshot(1)
	if len(files) != 1 || files[0].Metadata["capture_time"] != "2024-05-01T10:20:30" {
		t.Fatalf("replica 1 files = %+v, want refreshed metadata", files)
	}
	if files := runtime.replicaFilesSnapshot(2); len(files) != 1 || files[0].FileID != 200 {
		t.Fatalf("replica 2 files = %+v, want untouched", files)
	}
	if replica, _ := runtime.findReplica(2); replica.URI != "/two" {
		t.Fatalf("replica 2 URI = %q, want untouched /two", replica.URI)
	}
	shares := runtime.sharesSnapshot()
	gotNames := make([]string, 0, len(shares))
	for _, share := range shares {
		gotNames = append(gotNames, share.Name)
	}
	// Existing order is kept, removed shares of replica 1 are dropped, new shares are appended.
	if strings.Join(gotNames, ",") != "one-new,two-old,one-added" {
		t.Fatalf("shares = %v, want [one-new two-old one-added]", gotNames)
	}
	if cancelCalls != 0 || !runtime.replicaWatcherExists(1) {
		t.Fatalf("active replica watcher cancelCalls = %d exists = %t, want 0 and true", cancelCalls, runtime.replicaWatcherExists(1))
	}
}

func TestRuntimeScopedRefreshStateStopsDeletedReplicaWatcher(t *testing.T) {
	coordinator := &scopedRefreshCoordinator{
		replicas: []map[string]any{
			{"id": 1, "inventory_id": 3, "node_id": "node-a", "uri": "/one", "status": "deleted", "type": "filesystem"},
			{"id": 2, "inventory_id": 3, "node_id": "node-a", "uri": "/two", "status": "deleted", "type": "filesystem"},
		},
		shares: []map[string]any{},
	}
	runtime := newScopedRefreshRuntime(t, coordinator)
	cancelOne, cancelTwo := 0, 0
	runtime.watchers[1] = &runningReplicaWatcher{cancel: func() { cancelOne++ }}
	runtime.watchers[2] = &runningReplicaWatcher{cancel: func() { cancelTwo++ }}

	if ok := runtime.handleCommand(context.Background(), refreshStateCommand(`{"replica_id":1}`)); !ok {
		t.Fatal("handleCommand() = false, want true")
	}
	if len(coordinator.fileRequests) != 0 {
		t.Fatalf("file list requests = %v, want none for a deleted replica", coordinator.fileRequests)
	}
	if replica, ok := runtime.findReplica(1); !ok || replica.Status != "deleted" {
		t.Fatalf("replica 1 = %+v ok=%t, want deleted", replica, ok)
	}
	if files := runtime.replicaFilesSnapshot(1); len(files) != 0 {
		t.Fatalf("replica 1 files = %+v, want empty", files)
	}
	if cancelOne != 1 || runtime.replicaWatcherExists(1) {
		t.Fatalf("replica 1 watcher cancelCalls = %d exists = %t, want 1 and false", cancelOne, runtime.replicaWatcherExists(1))
	}
	// Replica 2 is outside the scope: its local state still says active, so its watcher keeps running.
	if cancelTwo != 0 || !runtime.replicaWatcherExists(2) {
		t.Fatalf("replica 2 watcher cancelCalls = %d exists = %t, want 0 and true", cancelTwo, runtime.replicaWatcherExists(2))
	}
	for _, share := range runtime.sharesSnapshot() {
		if share.ReplicaID == 1 {
			t.Fatalf("share %+v of replica 1 should be removed", share)
		}
	}
}

func TestRuntimeScopedRefreshStateRemovesUnassignedReplica(t *testing.T) {
	coordinator := &scopedRefreshCoordinator{
		replicas: []map[string]any{
			{"id": 2, "inventory_id": 3, "node_id": "node-a", "uri": "/two", "status": "active", "type": "filesystem"},
		},
		shares: []map[string]any{},
	}
	runtime := newScopedRefreshRuntime(t, coordinator)

	if ok := runtime.handleCommand(context.Background(), refreshStateCommand(`{"replica_id":1}`)); !ok {
		t.Fatal("handleCommand() = false, want true")
	}
	if _, ok := runtime.findReplica(1); ok {
		t.Fatal("replica 1 still in local state after coordinator stopped returning it")
	}
	if files := runtime.replicaFilesSnapshot(1); len(files) != 0 {
		t.Fatalf("replica 1 files = %+v, want empty", files)
	}
	if len(coordinator.fileRequests) != 0 {
		t.Fatalf("file list requests = %v, want none", coordinator.fileRequests)
	}
}

func TestRuntimeScopedRefreshStateUnknownReplicaFallsBackToFullRefresh(t *testing.T) {
	coordinator := &scopedRefreshCoordinator{
		replicas: []map[string]any{
			{"id": 1, "inventory_id": 3, "node_id": "node-a", "uri": "/one", "status": "active", "type": "filesystem"},
			{"id": 2, "inventory_id": 3, "node_id": "node-a", "uri": "/two", "status": "active", "type": "filesystem"},
		},
		shares: []map[string]any{},
	}
	runtime := newScopedRefreshRuntime(t, coordinator)

	if ok := runtime.handleCommand(context.Background(), refreshStateCommand(`{"replica_id":99}`)); !ok {
		t.Fatal("handleCommand() = false, want true")
	}
	if len(coordinator.fileRequests) != 2 {
		t.Fatalf("file list requests = %v, want full refresh of both replicas", coordinator.fileRequests)
	}
	if shares := runtime.sharesSnapshot(); len(shares) != 0 {
		t.Fatalf("shares = %+v, want full refresh to replace all shares", shares)
	}
}

func TestRuntimeRefreshStateEmptyPayloadDoesFullRefresh(t *testing.T) {
	for _, payload := range []string{``, `{}`} {
		coordinator := &scopedRefreshCoordinator{
			replicas: []map[string]any{
				{"id": 1, "inventory_id": 3, "node_id": "node-a", "uri": "/one", "status": "active", "type": "filesystem"},
				{"id": 2, "inventory_id": 3, "node_id": "node-a", "uri": "/two", "status": "active", "type": "filesystem"},
			},
			shares: []map[string]any{},
		}
		runtime := newScopedRefreshRuntime(t, coordinator)
		if ok := runtime.handleCommand(context.Background(), refreshStateCommand(payload)); !ok {
			t.Fatalf("handleCommand(%q) = false, want true", payload)
		}
		if len(coordinator.fileRequests) != 2 {
			t.Fatalf("payload %q file list requests = %v, want both replicas", payload, coordinator.fileRequests)
		}
	}
}

func TestRuntimeRefreshStateInvalidPayloadFails(t *testing.T) {
	coordinator := &scopedRefreshCoordinator{replicas: []map[string]any{}, shares: []map[string]any{}}
	runtime := newScopedRefreshRuntime(t, coordinator)
	if ok := runtime.handleCommand(context.Background(), refreshStateCommand(`{"replica_id":"x"}`)); ok {
		t.Fatal("handleCommand() = true, want false for invalid payload")
	}
	if len(coordinator.fileRequests) != 0 {
		t.Fatalf("file list requests = %v, want none", coordinator.fileRequests)
	}
}
