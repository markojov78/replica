package service

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"replica/internal/config"
	"replica/internal/db"
	"replica/internal/model"
	"replica/internal/repository"

	"gorm.io/gorm"
)

func TestEnsureReconcileCommandsForNode(t *testing.T) {
	tests := []struct {
		name            string
		existingStatus  model.CommandStatus
		existingPayload json.RawMessage
		wantCreated     int
		wantTotal       int64
	}{
		{name: "no command", wantCreated: 1, wantTotal: 1},
		{name: "pending command", existingStatus: model.NodeCommandStatusPending, wantCreated: 0, wantTotal: 1},
		{name: "failed command", existingStatus: model.NodeCommandStatusFailed, wantCreated: 1, wantTotal: 2},
		{name: "completed command", existingStatus: model.NodeCommandStatusCompleted, wantCreated: 1, wantTotal: 2},
		{name: "invalid pending payload", existingStatus: model.NodeCommandStatusPending, existingPayload: json.RawMessage(`{invalid`), wantCreated: 1, wantTotal: 2},
		{name: "pending command for other destination", existingStatus: model.NodeCommandStatusPending, existingPayload: json.RawMessage(`{"destination_replica_id":999}`), wantCreated: 1, wantTotal: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, svc, source, destination := newReconcileCommandTest(t)
			if tt.existingStatus != "" {
				payload := tt.existingPayload
				if len(payload) == 0 {
					payload, _ = json.Marshal(ReconcileReplicaCommandPayload{DestinationReplicaID: destination.ID})
				}
				if err := database.Create(&model.Command{
					NodeID:  destination.NodeID,
					Type:    model.NodeCommandTypeReconcileReplica,
					Status:  tt.existingStatus,
					Payload: payload,
				}).Error; err != nil {
					t.Fatalf("Create(command) error = %v", err)
				}
			}

			commands, err := svc.EnsureReconcileCommandsForNode(destination.NodeID)
			if err != nil {
				t.Fatalf("EnsureReconcileCommandsForNode() error = %v", err)
			}
			if len(commands) != tt.wantCreated {
				t.Fatalf("len(commands) = %d, want %d", len(commands), tt.wantCreated)
			}
			var total int64
			if err := database.Model(&model.Command{}).Count(&total).Error; err != nil {
				t.Fatalf("Count(commands) error = %v", err)
			}
			if total != tt.wantTotal {
				t.Fatalf("command count = %d, want %d", total, tt.wantTotal)
			}
			if tt.wantCreated == 1 {
				var payload ReconcileReplicaCommandPayload
				if err := json.Unmarshal(commands[0].Payload, &payload); err != nil {
					t.Fatalf("Unmarshal(command payload) error = %v", err)
				}
				if payload.SourceReplicaID != source.ID || payload.DestinationReplicaID != destination.ID || payload.SourceNodeAddress != source.Node.Address || payload.TransferToken == "" {
					t.Fatalf("payload = %+v, want centralized reconcile payload", payload)
				}
			}
		})
	}
}

func TestEnsureReconcileCommandsForNodeSkipsDestinationWithoutSource(t *testing.T) {
	database, svc, source, destinationWithoutSource := newReconcileCommandTest(t)
	if err := database.Model(&model.ReplicaFile{}).
		Where("replica_id = ?", source.ID).
		Update("status", model.ReplicaFileStatusPending).Error; err != nil {
		t.Fatalf("make source unavailable error = %v", err)
	}

	inventory := model.Inventory{Name: "second inventory", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(&inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := model.InventoryFile{InventoryID: inventory.ID, RelativeURI: "second.txt", Status: model.InventoryFileStatusActive, Version: 1}
	if err := database.Create(&file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	validSource := model.Replica{InventoryID: inventory.ID, NodeID: "node-a", URI: "/second-source", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	validDestination := model.Replica{InventoryID: inventory.ID, NodeID: destinationWithoutSource.NodeID, URI: "/second-destination", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	if err := database.Create(&validSource).Error; err != nil {
		t.Fatalf("Create(source) error = %v", err)
	}
	if err := database.Create(&validDestination).Error; err != nil {
		t.Fatalf("Create(destination) error = %v", err)
	}
	if err := database.Create(&[]model.ReplicaFile{
		{FileID: file.ID, ReplicaID: validSource.ID, Version: 1, Status: model.ReplicaFileStatusSynchronized},
		{FileID: file.ID, ReplicaID: validDestination.ID, Version: 0, Status: model.ReplicaFileStatusPending},
	}).Error; err != nil {
		t.Fatalf("Create(replica files) error = %v", err)
	}

	commands, err := svc.EnsureReconcileCommandsForNode(destinationWithoutSource.NodeID)
	if err != nil {
		t.Fatalf("EnsureReconcileCommandsForNode() error = %v", err)
	}
	if len(commands) != 1 {
		t.Fatalf("len(commands) = %d, want 1", len(commands))
	}
	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(commands[0].Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command payload) error = %v", err)
	}
	if payload.DestinationReplicaID != validDestination.ID {
		t.Fatalf("destination_replica_id = %d, want %d", payload.DestinationReplicaID, validDestination.ID)
	}
	var pending model.ReplicaFile
	if err := database.First(&pending, "replica_id = ?", destinationWithoutSource.ID).Error; err != nil {
		t.Fatalf("First(replica file) error = %v", err)
	}
	if pending.Status != model.ReplicaFileStatusPending {
		t.Fatalf("status = %q, want %q", pending.Status, model.ReplicaFileStatusPending)
	}
}

func TestUpdateReplicaFilePendingValidatesReconcileSource(t *testing.T) {
	database, svc, source, destination := newReconcileCommandTest(t)
	var destinationFile model.ReplicaFile
	if err := database.First(&destinationFile, "replica_id = ?", destination.ID).Error; err != nil {
		t.Fatalf("First(destination file) error = %v", err)
	}
	if err := database.Model(&destinationFile).Updates(map[string]any{
		"status":  model.ReplicaFileStatusSynchronized,
		"version": 1,
	}).Error; err != nil {
		t.Fatalf("synchronize destination error = %v", err)
	}

	if _, err := svc.UpdateFile(destination.ID, destinationFile.FileID, "pending"); err != nil {
		t.Fatalf("UpdateFile(pending with source) error = %v", err)
	}
	if err := database.Model(&destinationFile).Update("status", model.ReplicaFileStatusSynchronized).Error; err != nil {
		t.Fatalf("reset destination status error = %v", err)
	}
	if err := database.Model(&model.ReplicaFile{}).
		Where("replica_id = ? AND file_id = ?", source.ID, destinationFile.FileID).
		Update("status", model.ReplicaFileStatusPending).Error; err != nil {
		t.Fatalf("make source unavailable error = %v", err)
	}

	if _, err := svc.UpdateFile(destination.ID, destinationFile.FileID, "pending"); !errors.Is(err, ErrInvalidReplicaFileUpdate) {
		t.Fatalf("UpdateFile(pending without source) error = %v, want %v", err, ErrInvalidReplicaFileUpdate)
	}
	if err := database.First(&destinationFile, "replica_id = ?", destination.ID).Error; err != nil {
		t.Fatalf("First(destination file after rejection) error = %v", err)
	}
	if destinationFile.Status != model.ReplicaFileStatusSynchronized {
		t.Fatalf("destination status = %q, want %q", destinationFile.Status, model.ReplicaFileStatusSynchronized)
	}
}

func TestReplicaServiceUpdateClearsUpstreamReplica(t *testing.T) {
	database, svc, source, destination := newReconcileCommandTest(t)
	sourceID := source.ID
	if err := database.Model(&model.Replica{}).Where("id = ?", destination.ID).Update("upstream_replica_id", sourceID).Error; err != nil {
		t.Fatalf("set upstream replica error = %v", err)
	}

	updated, err := svc.Update(destination.ID, UpdateReplicaInput{UpstreamReplicaIDSet: true}, AuditContext{})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.UpstreamReplicaID != nil {
		t.Fatalf("updated.UpstreamReplicaID = %v, want nil", updated.UpstreamReplicaID)
	}
	var command model.Command
	if err := database.First(&command, "node_id = ? AND type = ?", destination.NodeID, model.NodeCommandTypeRefreshState).Error; err != nil {
		t.Fatalf("First(refresh_state command) error = %v", err)
	}
	if command.Status != model.NodeCommandStatusPending {
		t.Fatalf("command.Status = %q, want %q", command.Status, model.NodeCommandStatusPending)
	}
	var payload struct {
		ReplicaID uint `json:"replica_id"`
	}
	if err := json.Unmarshal(command.Payload, &payload); err != nil || payload.ReplicaID != destination.ID {
		t.Fatalf("refresh_state payload = %s, want replica_id %d (err=%v)", command.Payload, destination.ID, err)
	}
}

func TestReplicaServiceUpdateStorageProfile(t *testing.T) {
	database, svc, _, destination := newReconcileCommandTest(t)
	profile := "backblaze"

	updated, err := svc.Update(destination.ID, UpdateReplicaInput{StorageProfile: &profile}, AuditContext{})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.StorageProfile != "backblaze" {
		t.Fatalf("updated.StorageProfile = %q, want backblaze", updated.StorageProfile)
	}

	var replica model.Replica
	if err := database.First(&replica, "id = ?", destination.ID).Error; err != nil {
		t.Fatalf("First(replica) error = %v", err)
	}
	if replica.StorageProfile != "backblaze" {
		t.Fatalf("replica.StorageProfile = %q, want backblaze", replica.StorageProfile)
	}

	var command model.Command
	if err := database.First(&command, "node_id = ? AND type = ?", destination.NodeID, model.NodeCommandTypeRefreshState).Error; err != nil {
		t.Fatalf("First(refresh_state command) error = %v", err)
	}
	if command.Status != model.NodeCommandStatusPending {
		t.Fatalf("command.Status = %q, want %q", command.Status, model.NodeCommandStatusPending)
	}
}

func TestReplicaServiceUpdateFollowSymlinksQueuesRefreshThenScan(t *testing.T) {
	database, svc, _, destination := newReconcileCommandTest(t)
	delivered, unsubscribe := svc.nodes.Subscribe(destination.NodeID)
	defer unsubscribe()
	followSymlinks := true

	updated, err := svc.Update(destination.ID, UpdateReplicaInput{FollowSymlinks: &followSymlinks}, AuditContext{})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if !updated.FollowSymlinks {
		t.Fatal("updated.FollowSymlinks = false, want true")
	}

	var commands []model.Command
	if err := database.Where("node_id = ?", destination.NodeID).Order("id asc").Find(&commands).Error; err != nil {
		t.Fatalf("Find(commands) error = %v", err)
	}
	if len(commands) != 2 {
		t.Fatalf("len(commands) = %d, want 2", len(commands))
	}
	if commands[0].Type != model.NodeCommandTypeRefreshState || commands[1].Type != model.NodeCommandTypeScanReplica {
		t.Fatalf("command types = [%s, %s], want [refresh_state, scan_replica]", commands[0].Type, commands[1].Type)
	}
	var payload struct {
		ReplicaID uint `json:"replica_id"`
	}
	if err := json.Unmarshal(commands[1].Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(scan payload) error = %v", err)
	}
	if payload.ReplicaID != destination.ID {
		t.Fatalf("scan payload replica_id = %d, want %d", payload.ReplicaID, destination.ID)
	}
	for index, wantType := range []string{string(model.NodeCommandTypeRefreshState), string(model.NodeCommandTypeScanReplica)} {
		select {
		case command := <-delivered:
			if command.Type != wantType {
				t.Fatalf("delivered command %d type = %q, want %q", index, command.Type, wantType)
			}
		default:
			t.Fatalf("delivered command %d missing", index)
		}
	}

	if _, err := svc.Update(destination.ID, UpdateReplicaInput{FollowSymlinks: &followSymlinks}, AuditContext{}); err != nil {
		t.Fatalf("Update(unchanged) error = %v", err)
	}
	var count int64
	if err := database.Model(&model.Command{}).Where("node_id = ?", destination.NodeID).Count(&count).Error; err != nil {
		t.Fatalf("Count(commands) error = %v", err)
	}
	if count != 2 {
		t.Fatalf("command count after unchanged update = %d, want 2", count)
	}
}

func TestReplicaServiceDeleteCreatesRefreshStateCommand(t *testing.T) {
	database, svc, _, destination := newReconcileCommandTest(t)

	if _, err := svc.Delete(destination.ID, AuditContext{}); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	var command model.Command
	if err := database.First(&command, "node_id = ? AND type = ?", destination.NodeID, model.NodeCommandTypeRefreshState).Error; err != nil {
		t.Fatalf("First(refresh_state command) error = %v", err)
	}
	if command.Status != model.NodeCommandStatusPending {
		t.Fatalf("command.Status = %q, want %q", command.Status, model.NodeCommandStatusPending)
	}
}

func newReconcileCommandTest(t *testing.T) (*gorm.DB, *ReplicaService, model.Replica, model.Replica) {
	t.Helper()

	database, err := db.Open(config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "reconcile.db")})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}
	nodes := []model.Node{
		{ID: "node-a", Status: model.NodeStatusOnline, Secret: "ignored", Address: "https://source.example"},
		{ID: "node-b", Status: model.NodeStatusOnline, Secret: "ignored", Address: "https://destination.example"},
	}
	if err := database.Create(&nodes).Error; err != nil {
		t.Fatalf("Create(nodes) error = %v", err)
	}
	inventory := model.Inventory{Name: "inventory", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(&inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := model.InventoryFile{InventoryID: inventory.ID, RelativeURI: "file.txt", Status: model.InventoryFileStatusActive, Version: 1}
	if err := database.Create(&file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	source := model.Replica{InventoryID: inventory.ID, NodeID: "node-a", URI: "/source", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	destination := model.Replica{InventoryID: inventory.ID, NodeID: "node-b", URI: "/destination", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	if err := database.Create(&source).Error; err != nil {
		t.Fatalf("Create(source) error = %v", err)
	}
	if err := database.Create(&destination).Error; err != nil {
		t.Fatalf("Create(destination) error = %v", err)
	}
	if err := database.Create(&[]model.ReplicaFile{
		{FileID: file.ID, ReplicaID: source.ID, Version: 1, Status: model.ReplicaFileStatusSynchronized},
		{FileID: file.ID, ReplicaID: destination.ID, Version: 0, Status: model.ReplicaFileStatusPending},
	}).Error; err != nil {
		t.Fatalf("Create(replica files) error = %v", err)
	}
	settings := NewSettingService(repository.NewSettingRepository(database))
	if err := settings.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	source.Node = nodes[0]
	return database, NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settings), source, destination
}
