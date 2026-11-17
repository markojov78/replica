package service

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"replica/internal/config"
	"replica/internal/db"
	"replica/internal/model"
	"replica/internal/repository"
)

func TestInventoryServiceCreateCreatesPendingScanReplicaCommand(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "inventory-create-command.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewInventoryService(repository.NewInventoryRepository(database), nodeService)

	inventory, err := svc.Create(CreateInventoryInput{
		Name:        "Photos",
		NodeID:      "node-a",
		FolderURI:   stringPointer("/data/photos"),
		ReplicaType: string(model.ReplicaTypeFilesystem),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(inventory.Replicas) != 1 {
		t.Fatalf("len(inventory.Replicas) = %d, want 1", len(inventory.Replicas))
	}
	if inventory.Replicas[0].URI != "/data/photos" {
		t.Fatalf("inventory.Replicas[0].URI = %q, want %q", inventory.Replicas[0].URI, "/data/photos")
	}
	var folderFileCount int64
	if err := database.Model(&model.InventoryFile{}).Where("inventory_id = ?", inventory.ID).Count(&folderFileCount).Error; err != nil {
		t.Fatalf("Count(folder inventory files) error = %v", err)
	}
	if folderFileCount != 0 {
		t.Fatalf("folderFileCount = %d, want 0 before discovery", folderFileCount)
	}

	var command model.Command
	if err := database.First(&command, "node_id = ? AND type = ?", "node-a", model.NodeCommandTypeScanReplica).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	if command.Status != model.NodeCommandStatusPending {
		t.Fatalf("command.Status = %q, want %q", command.Status, model.NodeCommandStatusPending)
	}
	var refreshCommand model.Command
	if err := database.First(&refreshCommand, "node_id = ? AND type = ?", "node-a", model.NodeCommandTypeRefreshState).Error; err != nil {
		t.Fatalf("First(refresh_state command) error = %v", err)
	}
	if refreshCommand.Status != model.NodeCommandStatusPending {
		t.Fatalf("refreshCommand.Status = %q, want %q", refreshCommand.Status, model.NodeCommandStatusPending)
	}

	var payload struct {
		ReplicaID uint `json:"replica_id"`
	}
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.ReplicaID != inventory.Replicas[0].ID {
		t.Fatalf("payload.ReplicaID = %d, want %d", payload.ReplicaID, inventory.Replicas[0].ID)
	}
}

func TestInventoryServiceCreateAppliesDefaultReplicaOptions(t *testing.T) {
	tests := []struct {
		name           string
		folderURI      string
		storageProfile string
		followSymlinks bool
		wantType       model.ReplicaType
	}{
		{name: "filesystem follows symlinks", folderURI: "/data/photos", followSymlinks: true, wantType: model.ReplicaTypeFilesystem},
		{name: "SFTP follows file links", folderURI: "sftp://host/archive", storageProfile: "archive", followSymlinks: true, wantType: model.ReplicaTypeStorage},
		{name: "storage uses profile", folderURI: "s3://photos/archive", storageProfile: "aws", wantType: model.ReplicaTypeStorage},
		{name: "removable filesystem location", folderURI: "/media/archive", wantType: model.ReplicaTypeRemovable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, err := db.Open(config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "inventory-options.db")})
			if err != nil {
				t.Fatalf("db.Open() error = %v", err)
			}
			if err := db.AutoMigrate(database); err != nil {
				t.Fatalf("db.AutoMigrate() error = %v", err)
			}

			svc := NewInventoryService(repository.NewInventoryRepository(database))
			created, err := svc.Create(CreateInventoryInput{
				Name: "Photos", NodeID: "node-a", FolderURI: &tt.folderURI,
				ReplicaType:    string(tt.wantType),
				StorageProfile: tt.storageProfile, FollowSymlinks: tt.followSymlinks,
			}, AuditContext{})
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			if len(created.Replicas) != 1 {
				t.Fatalf("len(created.Replicas) = %d, want 1", len(created.Replicas))
			}
			replica := created.Replicas[0]
			if replica.Type != string(tt.wantType) || replica.StorageProfile != tt.storageProfile || replica.FollowSymlinks != tt.followSymlinks {
				t.Fatalf("default replica = %+v", replica)
			}
		})
	}
}

func TestInventoryServiceCreateRejectsInvalidDefaultReplicaOptions(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "invalid-inventory-options.db")})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}
	svc := NewInventoryService(repository.NewInventoryRepository(database))

	filesystemURI := "/data/photos"
	if _, err := svc.Create(CreateInventoryInput{Name: "Photos", NodeID: "node-a", FolderURI: &filesystemURI, ReplicaType: "filesystem", StorageProfile: "aws"}, AuditContext{}); !errors.Is(err, ErrInvalidReplicaStorageProfile) {
		t.Fatalf("Create(filesystem with profile) error = %v, want %v", err, ErrInvalidReplicaStorageProfile)
	}
	s3URI := "s3://photos/archive"
	if _, err := svc.Create(CreateInventoryInput{Name: "Photos", NodeID: "node-a", FolderURI: &s3URI, ReplicaType: "storage", FollowSymlinks: true}, AuditContext{}); !errors.Is(err, ErrInvalidReplicaFollowSymlinks) {
		t.Fatalf("Create(storage following symlinks) error = %v, want %v", err, ErrInvalidReplicaFollowSymlinks)
	}
	if _, err := svc.Create(CreateInventoryInput{Name: "Photos", NodeID: "node-a", FolderURI: &filesystemURI}, AuditContext{}); !errors.Is(err, ErrInvalidReplicaType) {
		t.Fatalf("Create(missing replica type) error = %v, want %v", err, ErrInvalidReplicaType)
	}
	if _, err := svc.Create(CreateInventoryInput{Name: "Photos", NodeID: "node-a", FolderURI: &filesystemURI, ReplicaType: "storage"}, AuditContext{}); !errors.Is(err, ErrInvalidInventoryURI) {
		t.Fatalf("Create(storage with filesystem URI) error = %v, want %v", err, ErrInvalidInventoryURI)
	}
	if _, err := svc.Create(CreateInventoryInput{Name: "Photos", NodeID: "node-a", FolderURI: &s3URI, ReplicaType: "filesystem"}, AuditContext{}); !errors.Is(err, ErrInvalidInventoryURI) {
		t.Fatalf("Create(filesystem with S3 URI) error = %v, want %v", err, ErrInvalidInventoryURI)
	}
}

func TestInventoryServiceCreateFileSetInventorySeedsPlaceholders(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "file-inventory-create.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	svc := NewInventoryService(repository.NewInventoryRepository(database))
	inventory, err := svc.Create(CreateInventoryInput{
		Name:        "Album",
		NodeID:      "node-a",
		ReplicaType: "filesystem",
		FileURIs: stringSlicePointer([]string{
			"/home/username/images/album/file1.jpg",
			"file:///home/username/images/album/subfolder/file2.jpg",
		}),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if inventory.Name != "Album" {
		t.Fatalf("inventory.Name = %q, want %q", inventory.Name, "Album")
	}
	if len(inventory.Replicas) != 1 || inventory.Replicas[0].URI != "file:///home/username/images/album" {
		t.Fatalf("inventory.Replicas = %+v, want one replica rooted at file:///home/username/images/album", inventory.Replicas)
	}
	if inventory.Replicas[0].InventoryType != string(model.InventoryTypeFile) {
		t.Fatalf("inventory.Replicas[0].InventoryType = %q, want %q", inventory.Replicas[0].InventoryType, model.InventoryTypeFile)
	}

	var files []model.InventoryFile
	if err := database.Where("inventory_id = ?", inventory.ID).Order("relative_uri asc").Find(&files).Error; err != nil {
		t.Fatalf("Find(inventory files) error = %v", err)
	}
	if len(files) != 2 || files[0].RelativeURI != "file1.jpg" || files[1].RelativeURI != "subfolder/file2.jpg" {
		t.Fatalf("files = %+v, want file-set placeholders", files)
	}
	for _, file := range files {
		if file.Status != model.InventoryFileStatusActive || file.Version != 0 || file.Size != 0 || file.Hash != "" || !file.Created.IsZero() || !file.Modified.IsZero() {
			t.Fatalf("file = %+v, want active placeholder at version 0", file)
		}
		var replicaFile model.ReplicaFile
		if err := database.Where("replica_id = ? AND file_id = ?", inventory.Replicas[0].ID, file.ID).First(&replicaFile).Error; err != nil {
			t.Fatalf("First(replica file) error = %v", err)
		}
		if replicaFile.Version != 0 || replicaFile.Status != model.ReplicaFileStatusSynchronized {
			t.Fatalf("replicaFile = %+v, want synchronized version 0", replicaFile)
		}
	}

	replicaService := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	now := time.Now().UTC()
	fileID := files[0].ID
	if err := replicaService.ReportFileChanges(inventory.Replicas[0].ID, "node-a", []ReplicaFileChangeInput{{
		FileID:          &fileID,
		Action:          string(model.ReplicaFileActionUpdated),
		RelativeURI:     "file1.jpg",
		FileSize:        42,
		FileSizeSet:     true,
		FileHash:        "database-hash",
		FileHashSet:     true,
		CreatedTime:     now,
		CreatedTimeSet:  true,
		ModifiedTime:    now,
		ModifiedTimeSet: true,
	}}); err != nil {
		t.Fatalf("ReportFileChanges() error = %v", err)
	}

	if err := database.First(&files[0], files[0].ID).Error; err != nil {
		t.Fatalf("First(updated inventory file) error = %v", err)
	}
	if files[0].Version != 1 || files[0].Size != 42 || files[0].Hash != "database-hash" {
		t.Fatalf("updated file = %+v, want version 1 with scanned metadata", files[0])
	}

	s3Files := []string{"s3://photos/album/a.jpg", "s3://photos/album/sub/b.jpg"}
	s3Inventory, err := svc.Create(CreateInventoryInput{
		Name:        "S3 album",
		NodeID:      "node-a",
		FileURIs:    &s3Files,
		ReplicaType: "storage",
	}, AuditContext{})
	if err != nil {
		t.Fatalf("Create(S3 file set) error = %v", err)
	}
	if len(s3Inventory.Replicas) != 1 ||
		s3Inventory.Replicas[0].URI != "s3://photos/album" ||
		s3Inventory.Replicas[0].Type != string(model.ReplicaTypeStorage) {
		t.Fatalf("S3 inventory replicas = %+v, want storage replica rooted at s3://photos/album", s3Inventory.Replicas)
	}
}

func TestResolveFileSetURIs(t *testing.T) {
	tests := []struct {
		name          string
		values        []string
		wantReplica   string
		wantRelatives []string
		wantErr       bool
	}{
		{
			name: "filesystem",
			values: []string{
				"/home/username/images/album1/file1.jpg",
				"file:///home/username/images/album1/subfolder/file3.jpg",
			},
			wantReplica:   "file:///home/username/images/album1",
			wantRelatives: []string{"file1.jpg", "subfolder/file3.jpg"},
		},
		{
			name:          "windows",
			values:        []string{`c:\dir\file.txt`, `C:\other\file2.txt`},
			wantReplica:   "file:///C:/",
			wantRelatives: []string{"dir/file.txt", "other/file2.txt"},
		},
		{
			name:          "s3",
			values:        []string{"s3://bucket/album/a.jpg", "s3://bucket/album/sub/b.jpg"},
			wantReplica:   "s3://bucket/album",
			wantRelatives: []string{"a.jpg", "sub/b.jpg"},
		},
		{name: "duplicate", values: []string{"/data/a.txt", "file:///data/a.txt"}, wantErr: true},
		{name: "mixed", values: []string{"/data/a.txt", "s3://bucket/a.txt"}, wantErr: true},
		{name: "different buckets", values: []string{"s3://a/a.txt", "s3://b/b.txt"}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			replica, relatives, err := resolveFileSetURIs(test.values)
			if test.wantErr {
				if err == nil {
					t.Fatalf("resolveFileSetURIs() = %q, %+v, nil; want error", replica, relatives)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveFileSetURIs() error = %v", err)
			}
			if replica != test.wantReplica || !reflect.DeepEqual(relatives, test.wantRelatives) {
				t.Fatalf("resolveFileSetURIs() = %q, %+v; want %q, %+v", replica, relatives, test.wantReplica, test.wantRelatives)
			}
		})
	}
}

func TestInventoryServiceCreateRejectsInvalidLocationSelection(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "invalid-inventory-create.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}
	svc := NewInventoryService(repository.NewInventoryRepository(database))

	inputs := []CreateInventoryInput{
		{Name: "Missing", NodeID: "node-a", ReplicaType: "filesystem"},
		{Name: "Both", NodeID: "node-a", ReplicaType: "filesystem", FolderURI: stringPointer("/data"), FileURIs: stringSlicePointer([]string{"/data/a.txt"})},
		{Name: "Empty folder", NodeID: "node-a", ReplicaType: "filesystem", FolderURI: stringPointer("")},
		{Name: "Empty list", NodeID: "node-a", ReplicaType: "filesystem", FileURIs: stringSlicePointer([]string{})},
		{Name: "Empty file", NodeID: "node-a", ReplicaType: "filesystem", FileURIs: stringSlicePointer([]string{""})},
		{Name: "Duplicate", NodeID: "node-a", ReplicaType: "filesystem", FileURIs: stringSlicePointer([]string{"/data/a.txt", "file:///data/a.txt"})},
		{Name: "", NodeID: "node-a", ReplicaType: "filesystem", FolderURI: stringPointer("/data")},
	}
	for _, input := range inputs {
		if _, err := svc.Create(input, AuditContext{}); !errors.Is(err, ErrInvalidInventoryURI) {
			t.Fatalf("Create(%+v) error = %v, want %v", input, err, ErrInvalidInventoryURI)
		}
	}
}

func stringPointer(value string) *string {
	return &value
}

func stringSlicePointer(value []string) *[]string {
	return &value
}

func TestInventoryServiceDeleteRejectsActiveReplicas(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "inventory-delete-active-replicas.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "Photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	replicas := []model.Replica{
		{InventoryID: inventory.ID, NodeID: "node-a", URI: "/data/active", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-b", URI: "/data/deleted", Status: model.ReplicaStatusDeleted, Type: model.ReplicaTypeFilesystem},
	}
	if err := database.Create(&replicas).Error; err != nil {
		t.Fatalf("Create(replicas) error = %v", err)
	}

	svc := NewInventoryService(repository.NewInventoryRepository(database))
	if _, err := svc.Delete(inventory.ID, AuditContext{}); err != ErrInventoryHasActiveReplica {
		t.Fatalf("Delete() error = %v, want %v", err, ErrInventoryHasActiveReplica)
	}

	var storedInventory model.Inventory
	if err := database.First(&storedInventory, inventory.ID).Error; err != nil {
		t.Fatalf("First(inventory) error = %v", err)
	}
	if storedInventory.Status != model.InventoryStatusActive {
		t.Fatalf("storedInventory.Status = %q, want %q", storedInventory.Status, model.InventoryStatusActive)
	}

	var replicaCount int64
	if err := database.Model(&model.Replica{}).Where("inventory_id = ?", inventory.ID).Count(&replicaCount).Error; err != nil {
		t.Fatalf("Count(replicas) error = %v", err)
	}
	if replicaCount != 2 {
		t.Fatalf("replicaCount = %d, want 2", replicaCount)
	}

	replicas[0].Status = model.ReplicaStatusDeleted
	if err := database.Save(&replicas[0]).Error; err != nil {
		t.Fatalf("Save(active replica as deleted) error = %v", err)
	}
	deletedInventory, err := svc.Delete(inventory.ID, AuditContext{})
	if err != nil {
		t.Fatalf("Delete() after deleting replicas error = %v", err)
	}
	if deletedInventory.Status != string(model.InventoryStatusDeleted) {
		t.Fatalf("deletedInventory.Status = %q, want %q", deletedInventory.Status, model.InventoryStatusDeleted)
	}
	if len(deletedInventory.Replicas) != 2 {
		t.Fatalf("len(deletedInventory.Replicas) = %d, want 2", len(deletedInventory.Replicas))
	}
}

func TestInventoryServiceCreateReplicaPopulatesPendingFilesAndCommand(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-create-command.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{
		Name:   "Photos",
		Status: model.InventoryStatusActive,
		Type:   model.InventoryTypeFolder,
	}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&[]model.Node{
		{ID: "node-a", Status: model.NodeStatusOffline, Secret: "secret", Address: "https://node-a.example"},
		{ID: "node-b", Status: model.NodeStatusOffline, Secret: "secret", Address: "https://node-b.example"},
	}).Error; err != nil {
		t.Fatalf("Create(nodes) error = %v", err)
	}

	files := []model.InventoryFile{
		{
			InventoryID: inventory.ID,
			RelativeURI: "one.jpg",
			Status:      model.InventoryFileStatusActive,
			Size:        100,
			Hash:        "hash-one",
			Version:     3,
			Created:     time.Now().UTC(),
			Modified:    time.Now().UTC(),
		},
		{
			InventoryID: inventory.ID,
			RelativeURI: "two.jpg",
			Status:      model.InventoryFileStatusActive,
			Size:        200,
			Hash:        "hash-two",
			Version:     4,
			Created:     time.Now().UTC(),
			Modified:    time.Now().UTC(),
		},
	}
	if err := database.Create(&files).Error; err != nil {
		t.Fatalf("Create(files) error = %v", err)
	}
	sourceReplica := model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/photos",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(&sourceReplica).Error; err != nil {
		t.Fatalf("Create(sourceReplica) error = %v", err)
	}
	if err := database.Create(&[]model.ReplicaFile{
		{FileID: files[0].ID, ReplicaID: sourceReplica.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized},
		{FileID: files[1].ID, ReplicaID: sourceReplica.ID, Version: 4, Status: model.ReplicaFileStatusSynchronized},
	}).Error; err != nil {
		t.Fatalf("Create(sourceReplicaFiles) error = %v", err)
	}
	sameNodeSourceReplica := model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-b",
		URI:         "/data/local-cache",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(&sameNodeSourceReplica).Error; err != nil {
		t.Fatalf("Create(sameNodeSourceReplica) error = %v", err)
	}
	if err := database.Create(&[]model.ReplicaFile{
		{FileID: files[0].ID, ReplicaID: sameNodeSourceReplica.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized},
		{FileID: files[1].ID, ReplicaID: sameNodeSourceReplica.ID, Version: 4, Status: model.ReplicaFileStatusSynchronized},
	}).Error; err != nil {
		t.Fatalf("Create(sameNodeSourceReplicaFiles) error = %v", err)
	}
	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}

	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	inventoryRepo := repository.NewInventoryRepository(database)
	svc := NewReplicaService(repository.NewReplicaRepository(database), inventoryRepo, nodeService, settingService)

	replica, err := svc.Create(CreateReplicaInput{
		InventoryID: inventory.ID,
		NodeID:      "node-b",
		URI:         "s3://bucket/photos",
		Type:        string(model.ReplicaTypeStorage),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var replicaFiles []model.ReplicaFile
	if err := database.Where("replica_id = ?", replica.ID).Order("file_id asc").Find(&replicaFiles).Error; err != nil {
		t.Fatalf("Find(replicaFiles) error = %v", err)
	}
	if len(replicaFiles) != len(files) {
		t.Fatalf("len(replicaFiles) = %d, want %d", len(replicaFiles), len(files))
	}
	for i, replicaFile := range replicaFiles {
		if replicaFile.FileID != files[i].ID {
			t.Fatalf("replicaFiles[%d].FileID = %d, want %d", i, replicaFile.FileID, files[i].ID)
		}
		if replicaFile.Version != 0 {
			t.Fatalf("replicaFiles[%d].Version = %d, want 0", i, replicaFile.Version)
		}
		if replicaFile.Status != model.ReplicaFileStatusPending {
			t.Fatalf("replicaFiles[%d].Status = %q, want %q", i, replicaFile.Status, model.ReplicaFileStatusPending)
		}
	}

	var command model.Command
	if err := database.First(&command, "node_id = ? AND type = ?", "node-b", model.NodeCommandTypeReconcileReplica).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	if command.Status != model.NodeCommandStatusPending {
		t.Fatalf("command.Status = %q, want %q", command.Status, model.NodeCommandStatusPending)
	}
	var refreshCommand model.Command
	if err := database.First(&refreshCommand, "node_id = ? AND type = ?", "node-b", model.NodeCommandTypeRefreshState).Error; err != nil {
		t.Fatalf("First(refresh_state command) error = %v", err)
	}
	if refreshCommand.Status != model.NodeCommandStatusPending {
		t.Fatalf("refreshCommand.Status = %q, want %q", refreshCommand.Status, model.NodeCommandStatusPending)
	}
	// Replica creation keeps the full node refresh.
	if strings.Contains(string(refreshCommand.Payload), "replica_id") {
		t.Fatalf("refreshCommand.Payload = %s, want full refresh", refreshCommand.Payload)
	}

	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.DestinationReplicaID != replica.ID {
		t.Fatalf("payload.DestinationReplicaID = %d, want %d", payload.DestinationReplicaID, replica.ID)
	}
	if payload.SourceReplicaID != sameNodeSourceReplica.ID || payload.SourceNodeID != "node-b" || payload.SourceNodeAddress != "https://node-b.example" || payload.TransferToken == "" {
		t.Fatalf("payload = %+v, want source replica/node/address and transfer token", payload)
	}
}

func TestReplicaServiceCreateValidatesUpstreamReplica(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-create-upstream.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventoryA := &model.Inventory{Name: "a", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	inventoryB := &model.Inventory{Name: "b", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventoryA).Error; err != nil {
		t.Fatalf("Create(inventoryA) error = %v", err)
	}
	if err := database.Create(inventoryB).Error; err != nil {
		t.Fatalf("Create(inventoryB) error = %v", err)
	}
	if err := database.Create(&[]model.Node{
		{ID: "node-a", Status: model.NodeStatusOffline, Secret: "secret", Address: "https://node-a.example"},
		{ID: "node-c", Status: model.NodeStatusOffline, Secret: "secret", Address: "https://node-c.example"},
	}).Error; err != nil {
		t.Fatalf("Create(nodes) error = %v", err)
	}
	upstream := &model.Replica{
		InventoryID: inventoryA.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	foreignUpstream := &model.Replica{
		InventoryID: inventoryB.ID,
		NodeID:      "node-b",
		URI:         "/data/b",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	deletedUpstream := &model.Replica{
		InventoryID: inventoryA.ID,
		NodeID:      "node-a",
		URI:         "/data/deleted",
		Status:      model.ReplicaStatusDeleted,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(upstream).Error; err != nil {
		t.Fatalf("Create(upstream) error = %v", err)
	}
	if err := database.Create(foreignUpstream).Error; err != nil {
		t.Fatalf("Create(foreignUpstream) error = %v", err)
	}
	if err := database.Create(deletedUpstream).Error; err != nil {
		t.Fatalf("Create(deletedUpstream) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), settingService)
	upstreamID := upstream.ID
	replica, err := svc.Create(CreateReplicaInput{
		InventoryID:       inventoryA.ID,
		NodeID:            "node-c",
		URI:               "/data/c",
		Type:              string(model.ReplicaTypeFilesystem),
		UpstreamReplicaID: &upstreamID,
	}, AuditContext{})
	if err != nil {
		t.Fatalf("Create(valid upstream) error = %v", err)
	}
	if replica.UpstreamReplicaID == nil || *replica.UpstreamReplicaID != upstream.ID {
		t.Fatalf("replica.UpstreamReplicaID = %v, want %d", replica.UpstreamReplicaID, upstream.ID)
	}

	foreignID := foreignUpstream.ID
	if _, err := svc.Create(CreateReplicaInput{
		InventoryID:       inventoryA.ID,
		NodeID:            "node-d",
		URI:               "/data/d",
		Type:              string(model.ReplicaTypeFilesystem),
		UpstreamReplicaID: &foreignID,
	}, AuditContext{}); err != ErrInvalidReplicaUpstream {
		t.Fatalf("Create(foreign upstream) error = %v, want %v", err, ErrInvalidReplicaUpstream)
	}

	deletedID := deletedUpstream.ID
	if _, err := svc.Create(CreateReplicaInput{
		InventoryID:       inventoryA.ID,
		NodeID:            "node-e",
		URI:               "/data/e",
		Type:              string(model.ReplicaTypeFilesystem),
		UpstreamReplicaID: &deletedID,
	}, AuditContext{}); err != ErrInvalidReplicaUpstream {
		t.Fatalf("Create(deleted upstream) error = %v, want %v", err, ErrInvalidReplicaUpstream)
	}
}

func TestReplicaServiceRejectsActiveReplicaOnDeletedInventory(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-deleted-inventory.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "deleted", Status: model.InventoryStatusDeleted, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-a", Status: model.NodeStatusOffline, Secret: "secret"}).Error; err != nil {
		t.Fatalf("Create(node) error = %v", err)
	}
	replica := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/deleted",
		Status:      model.ReplicaStatusDeleted,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	if _, err := svc.Create(CreateReplicaInput{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/new",
		Type:        string(model.ReplicaTypeFilesystem),
	}, AuditContext{}); err != ErrInventoryDeleted {
		t.Fatalf("Create() error = %v, want %v", err, ErrInventoryDeleted)
	}

	active := string(model.ReplicaStatusActive)
	if _, err := svc.Update(replica.ID, UpdateReplicaInput{Status: &active}, AuditContext{}); err != ErrInventoryDeleted {
		t.Fatalf("Update(enable) error = %v, want %v", err, ErrInventoryDeleted)
	}

	deleted := string(model.ReplicaStatusDeleted)
	if _, err := svc.Update(replica.ID, UpdateReplicaInput{Status: &deleted}, AuditContext{}); err != nil {
		t.Fatalf("Update(keep deleted) error = %v", err)
	}
}

func TestReplicaServiceRejectsUndeleteWhenActiveReplicaUsesLocation(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-active-location.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "active", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	replicas := []model.Replica{
		{InventoryID: inventory.ID, NodeID: "node-a", URI: "/data/shared", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-a", URI: "/data/shared", Status: model.ReplicaStatusDeleted, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-b", URI: "/data/shared", Status: model.ReplicaStatusDeleted, Type: model.ReplicaTypeFilesystem},
	}
	if err := database.Create(&replicas).Error; err != nil {
		t.Fatalf("Create(replicas) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	active := string(model.ReplicaStatusActive)
	_, err = svc.Update(replicas[1].ID, UpdateReplicaInput{Status: &active}, AuditContext{})
	var conflict *ActiveReplicaLocationError
	if !errors.As(err, &conflict) {
		t.Fatalf("Update(conflict) error = %v, want ActiveReplicaLocationError", err)
	}
	wantMessage := "Active replica 1 on node-a is already using overlapping location /data/shared"
	if conflict.Error() != wantMessage {
		t.Fatalf("conflict.Error() = %q, want %q", conflict.Error(), wantMessage)
	}

	if _, err := svc.Update(replicas[2].ID, UpdateReplicaInput{Status: &active}, AuditContext{}); err != nil {
		t.Fatalf("Update(different node) error = %v", err)
	}
}

func TestReplicaServiceRejectsDeleteWithActiveShare(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-active-share.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "shared", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	replica := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/shared",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	share := &model.Share{
		ReplicaID: replica.ID,
		Name:      "Shared",
		Status:    model.ShareStatusActive,
	}
	if err := database.Create(share).Error; err != nil {
		t.Fatalf("Create(share) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	if _, err := svc.Delete(replica.ID, AuditContext{}); err != ErrReplicaHasActiveShare {
		t.Fatalf("Delete(active share) error = %v, want %v", err, ErrReplicaHasActiveShare)
	}

	if err := database.Model(share).Update("status", model.ShareStatusDeleted).Error; err != nil {
		t.Fatalf("Update(share deleted) error = %v", err)
	}
	if _, err := svc.Delete(replica.ID, AuditContext{}); err != nil {
		t.Fatalf("Delete(deleted share) error = %v", err)
	}
}

func TestInventoryServiceListReplicaFiles(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-files-list.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{
		InventoryID: 1,
		NodeID:      "node-a",
		URI:         "/data",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    10,
		ReplicaID: replica.ID,
		Version:   2,
		Status:    model.ReplicaFileStatusSynchronized,
	}).Error; err != nil {
		t.Fatalf("Create(replica_file) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))

	files, err := svc.ListFiles(replica.ID, 1, 20, ReplicaFileListFilter{})
	if err != nil {
		t.Fatalf("ListFiles() error = %v", err)
	}
	if len(files.Items) != 1 {
		t.Fatalf("len(files.Items) = %d, want 1", len(files.Items))
	}
	if files.Items[0].ReplicaID != replica.ID {
		t.Fatalf("files.Items[0].ReplicaID = %d, want %d", files.Items[0].ReplicaID, replica.ID)
	}
	if files.Items[0].FileID != 10 {
		t.Fatalf("files.Items[0].FileID = %d, want %d", files.Items[0].FileID, 10)
	}
}

func TestInventoryServiceListReplicaFilesWithFilters(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-files-filter.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{
		InventoryID: 1,
		NodeID:      "node-a",
		URI:         "/data",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    10,
		ReplicaID: replica.ID,
		Version:   2,
		Status:    model.ReplicaFileStatusSynchronized,
	}).Error; err != nil {
		t.Fatalf("Create(replica_file synchronized) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    11,
		ReplicaID: replica.ID,
		Version:   3,
		Status:    model.ReplicaFileStatusPending,
	}).Error; err != nil {
		t.Fatalf("Create(replica_file pending) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))

	version := uint(3)
	files, err := svc.ListFiles(replica.ID, 1, 20, ReplicaFileListFilter{
		Status:  string(model.ReplicaFileStatusPending),
		Version: &version,
	})
	if err != nil {
		t.Fatalf("ListFiles(filtered) error = %v", err)
	}
	if len(files.Items) != 1 {
		t.Fatalf("len(files.Items) = %d, want 1", len(files.Items))
	}
	if files.Items[0].FileID != 11 {
		t.Fatalf("files.Items[0].FileID = %d, want %d", files.Items[0].FileID, 11)
	}
	if files.Items[0].Status != string(model.ReplicaFileStatusPending) {
		t.Fatalf("files.Items[0].Status = %q, want %q", files.Items[0].Status, model.ReplicaFileStatusPending)
	}

	files, err = svc.ListFiles(replica.ID, 1, 20, ReplicaFileListFilter{Order: "desc"})
	if err != nil {
		t.Fatalf("ListFiles(descending) error = %v", err)
	}
	if len(files.Items) != 2 || files.Items[0].FileID != 11 || files.Items[1].FileID != 10 {
		t.Fatalf("ListFiles(descending) = %+v, want descending file_id order", files.Items)
	}
	if _, err := svc.ListFiles(replica.ID, 1, 20, ReplicaFileListFilter{Order: "up"}); err != ErrInvalidListOrder {
		t.Fatalf("ListFiles(invalid order) error = %v, want %v", err, ErrInvalidListOrder)
	}
}

func TestInventoryServiceListReplicaFilesRejectsInvalidStatus(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-files-invalid-status.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{
		InventoryID: 1,
		NodeID:      "node-a",
		URI:         "/data",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))

	if _, err := svc.ListFiles(replica.ID, 1, 20, ReplicaFileListFilter{Status: "invalid"}); err != ErrInvalidReplicaFileStatus {
		t.Fatalf("ListFiles(invalid status) error = %v, want %v", err, ErrInvalidReplicaFileStatus)
	}
}

func TestInventoryAndReplicaListsFilterByStatus(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "status-list-filters.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventories := []model.Inventory{
		{Name: "Active", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder},
		{Name: "Deleted", Status: model.InventoryStatusDeleted, Type: model.InventoryTypeFolder},
	}
	if err := database.Create(&inventories).Error; err != nil {
		t.Fatalf("Create(inventories) error = %v", err)
	}
	files := []model.InventoryFile{
		{InventoryID: inventories[0].ID, RelativeURI: "active.txt", Status: model.InventoryFileStatusActive},
		{InventoryID: inventories[0].ID, RelativeURI: "deleted.txt", Status: model.InventoryFileStatusDeleted},
	}
	if err := database.Create(&files).Error; err != nil {
		t.Fatalf("Create(files) error = %v", err)
	}
	replicas := []model.Replica{
		{InventoryID: inventories[0].ID, NodeID: "node-a", URI: "/active", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventories[0].ID, NodeID: "node-b", URI: "/deleted", Status: model.ReplicaStatusDeleted, Type: model.ReplicaTypeFilesystem},
	}
	if err := database.Create(&replicas).Error; err != nil {
		t.Fatalf("Create(replicas) error = %v", err)
	}

	inventoryService := NewInventoryService(repository.NewInventoryRepository(database))
	inventoryList, err := inventoryService.List(1, 20, InventoryListFilter{Status: " active "})
	if err != nil {
		t.Fatalf("List(inventories filtered) error = %v", err)
	}
	if inventoryList.Total != 1 || len(inventoryList.Items) != 1 || inventoryList.Items[0].Status != string(model.InventoryStatusActive) {
		t.Fatalf("inventoryList = %+v, want one active inventory", inventoryList)
	}

	fileList, err := inventoryService.ListFiles(inventories[0].ID, 1, 20, InventoryFileListFilter{Status: string(model.InventoryFileStatusDeleted)})
	if err != nil {
		t.Fatalf("ListFiles(filtered) error = %v", err)
	}
	if fileList.Total != 1 || len(fileList.Items) != 1 || fileList.Items[0].Status != string(model.InventoryFileStatusDeleted) {
		t.Fatalf("fileList = %+v, want one deleted inventory file", fileList)
	}
	fileList, err = inventoryService.ListFiles(inventories[0].ID, 1, 20, InventoryFileListFilter{Sort: "name", Order: "desc"})
	if err != nil {
		t.Fatalf("ListFiles(sorted) error = %v", err)
	}
	if len(fileList.Items) != 2 || fileList.Items[0].RelativeURI != "deleted.txt" || fileList.Items[1].RelativeURI != "active.txt" {
		t.Fatalf("ListFiles(sorted) = %+v, want descending name order", fileList.Items)
	}
	if _, err := inventoryService.ListFiles(inventories[0].ID, 1, 20, InventoryFileListFilter{Sort: "hash"}); err != ErrInvalidInventoryFileSort {
		t.Fatalf("ListFiles(invalid sort) error = %v, want %v", err, ErrInvalidInventoryFileSort)
	}
	if _, err := inventoryService.ListFiles(inventories[0].ID, 1, 20, InventoryFileListFilter{Order: "up"}); err != ErrInvalidListOrder {
		t.Fatalf("ListFiles(invalid order) error = %v, want %v", err, ErrInvalidListOrder)
	}

	replicaService := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	replicaList, err := replicaService.ListPage(1, 20, ReplicaListFilter{Status: string(model.ReplicaStatusDeleted)})
	if err != nil {
		t.Fatalf("ListPage(replicas filtered) error = %v", err)
	}
	if replicaList.Total != 1 || len(replicaList.Items) != 1 || replicaList.Items[0].Status != string(model.ReplicaStatusDeleted) {
		t.Fatalf("replicaList = %+v, want one deleted replica", replicaList)
	}

	if _, err := inventoryService.List(1, 20, InventoryListFilter{Status: "invalid"}); err != ErrInvalidInventoryStatus {
		t.Fatalf("List(invalid status) error = %v, want %v", err, ErrInvalidInventoryStatus)
	}
	if _, err := inventoryService.ListFiles(inventories[0].ID, 1, 20, InventoryFileListFilter{Status: "invalid"}); err != ErrInvalidInventoryFileStatus {
		t.Fatalf("ListFiles(invalid status) error = %v, want %v", err, ErrInvalidInventoryFileStatus)
	}
	if _, err := replicaService.ListPage(1, 20, ReplicaListFilter{Status: "invalid"}); err != ErrInvalidReplicaStatus {
		t.Fatalf("ListPage(invalid status) error = %v, want %v", err, ErrInvalidReplicaStatus)
	}
}

func TestInventoryServiceListFileJournal(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "file-journal-list.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := model.Inventory{Name: "Photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(&inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := model.InventoryFile{InventoryID: inventory.ID, RelativeURI: "photo.jpg", Status: model.InventoryFileStatusActive}
	if err := database.Create(&file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	entries := []model.FileJournal{
		{FileID: file.ID, InventoryID: inventory.ID, ReplicaID: 1, Version: 1, Action: model.FileJournalActionCreated, Timestamp: time.Date(2026, 5, 19, 12, 0, 0, 0, time.UTC)},
		{FileID: file.ID, InventoryID: inventory.ID, ReplicaID: 2, Version: 2, Action: model.FileJournalActionUpdated, Timestamp: time.Date(2026, 5, 20, 8, 15, 30, 0, time.UTC)},
	}
	if err := database.Create(&entries).Error; err != nil {
		t.Fatalf("Create(entries) error = %v", err)
	}

	svc := NewInventoryService(repository.NewInventoryRepository(database))
	result, err := svc.ListFileJournal(inventory.ID, file.ID, 1, 1, "desc")
	if err != nil {
		t.Fatalf("ListFileJournal() error = %v", err)
	}
	if result.Total != 2 || result.Page != 1 || result.Count != 1 || len(result.Items) != 1 || result.Items[0].Version != 2 {
		t.Fatalf("ListFileJournal() = %+v, want first descending entry and total 2", result)
	}
	if result.Items[0].Action != string(model.FileJournalActionUpdated) || !result.Items[0].Timestamp.Equal(entries[1].Timestamp) {
		t.Fatalf("ListFileJournal().Items[0] = %+v, want updated entry", result.Items[0])
	}
	if _, err := svc.ListFileJournal(inventory.ID, file.ID, 1, 20, "up"); err != ErrInvalidListOrder {
		t.Fatalf("ListFileJournal(invalid order) error = %v, want %v", err, ErrInvalidListOrder)
	}
	if _, err := svc.ListFileJournal(inventory.ID, 999, 1, 20, "asc"); err != ErrInventoryFileNotFound {
		t.Fatalf("ListFileJournal(missing file) error = %v, want %v", err, ErrInventoryFileNotFound)
	}
}

func TestReplicaListIncludesSyncStatusSummary(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-sync-status.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := model.Inventory{Name: "Documents", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(&inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	files := []model.InventoryFile{
		{InventoryID: inventory.ID, RelativeURI: "error.txt", Status: model.InventoryFileStatusActive},
		{InventoryID: inventory.ID, RelativeURI: "conflict.txt", Status: model.InventoryFileStatusActive},
		{InventoryID: inventory.ID, RelativeURI: "pending.txt", Status: model.InventoryFileStatusActive},
		{InventoryID: inventory.ID, RelativeURI: "changed.txt", Status: model.InventoryFileStatusActive},
		{InventoryID: inventory.ID, RelativeURI: "sync.txt", Status: model.InventoryFileStatusActive},
	}
	if err := database.Create(&files).Error; err != nil {
		t.Fatalf("Create(files) error = %v", err)
	}
	replicas := []model.Replica{
		{InventoryID: inventory.ID, NodeID: "node-a", URI: "/error", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-b", URI: "/conflict", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-c", URI: "/pending", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-d", URI: "/changed", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
		{InventoryID: inventory.ID, NodeID: "node-e", URI: "/synchronized", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem},
	}
	if err := database.Create(&replicas).Error; err != nil {
		t.Fatalf("Create(replicas) error = %v", err)
	}
	replicaFiles := []model.ReplicaFile{
		{FileID: files[0].ID, ReplicaID: replicas[0].ID, Status: model.ReplicaFileStatusError},
		{FileID: files[1].ID, ReplicaID: replicas[0].ID, Status: model.ReplicaFileStatusConflict},
		{FileID: files[1].ID, ReplicaID: replicas[1].ID, Status: model.ReplicaFileStatusConflict},
		{FileID: files[2].ID, ReplicaID: replicas[1].ID, Status: model.ReplicaFileStatusPending},
		{FileID: files[2].ID, ReplicaID: replicas[2].ID, Status: model.ReplicaFileStatusPending},
		{FileID: files[3].ID, ReplicaID: replicas[2].ID, Status: model.ReplicaFileStatusChanged},
		{FileID: files[3].ID, ReplicaID: replicas[3].ID, Status: model.ReplicaFileStatusChanged},
		{FileID: files[4].ID, ReplicaID: replicas[4].ID, Status: model.ReplicaFileStatusSynchronized},
	}
	if err := database.Create(&replicaFiles).Error; err != nil {
		t.Fatalf("Create(replicaFiles) error = %v", err)
	}

	replicaService := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	replicaList, err := replicaService.ListPage(1, 20, ReplicaListFilter{})
	if err != nil {
		t.Fatalf("ListPage(replicas) error = %v", err)
	}

	want := map[uint]string{
		replicas[0].ID: string(model.ReplicaFileStatusError),
		replicas[1].ID: string(model.ReplicaFileStatusConflict),
		replicas[2].ID: string(model.ReplicaFileStatusPending),
		replicas[3].ID: string(model.ReplicaFileStatusChanged),
		replicas[4].ID: string(model.ReplicaFileStatusSynchronized),
	}
	for _, item := range replicaList.Items {
		if item.SyncStatus != want[item.ID] {
			t.Fatalf("replica %d sync_status = %q, want %q", item.ID, item.SyncStatus, want[item.ID])
		}
	}

	replica, err := replicaService.Get(replicas[0].ID)
	if err != nil {
		t.Fatalf("Get(replica) error = %v", err)
	}
	if replica.SyncStatus != string(model.ReplicaFileStatusError) {
		t.Fatalf("Get(replica).SyncStatus = %q, want error", replica.SyncStatus)
	}
}

func TestInventoryServiceGetReplicaFile(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-get.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{
		InventoryID: 1,
		NodeID:      "node-a",
		URI:         "/data",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	replicaFile := &model.ReplicaFile{
		FileID:    10,
		ReplicaID: replica.ID,
		Version:   2,
		Status:    model.ReplicaFileStatusSynchronized,
	}
	if err := database.Create(replicaFile).Error; err != nil {
		t.Fatalf("Create(replica_file) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))

	file, err := svc.GetFile(replica.ID, replicaFile.FileID)
	if err != nil {
		t.Fatalf("GetFile() error = %v", err)
	}
	if file.ID != replicaFile.FileID {
		t.Fatalf("file.ID = %d, want %d", file.ID, replicaFile.FileID)
	}
	if file.Status != string(model.ReplicaFileStatusSynchronized) {
		t.Fatalf("file.Status = %q, want %q", file.Status, model.ReplicaFileStatusSynchronized)
	}
}

func TestInventoryServiceGetReplicaFileNotFound(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-not-found.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{
		InventoryID: 1,
		NodeID:      "node-a",
		URI:         "/data",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))

	if _, err := svc.GetFile(replica.ID, 999); err != ErrReplicaFileNotFound {
		t.Fatalf("GetFile() error = %v, want %v", err, ErrReplicaFileNotFound)
	}
}

func TestReplicaServiceUpdateFileStatus(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-update.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	replica := &model.Replica{InventoryID: 1, NodeID: "node-a", URI: "/data", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	files := []model.ReplicaFile{
		{FileID: 10, ReplicaID: replica.ID, Version: 2, Status: model.ReplicaFileStatusError},
		{FileID: 11, ReplicaID: replica.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized},
	}
	if err := database.Create(&files).Error; err != nil {
		t.Fatalf("Create(replica files) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	updated, err := svc.UpdateFile(replica.ID, 10, "pending")
	if err != nil {
		t.Fatalf("UpdateFile(pending) error = %v", err)
	}
	if updated.Status != string(model.ReplicaFileStatusPending) || updated.Version != 2 {
		t.Fatalf("UpdateFile(pending) = %+v", updated)
	}
	updated, err = svc.UpdateFile(replica.ID, 11, "changed")
	if err != nil {
		t.Fatalf("UpdateFile(changed) error = %v", err)
	}
	if updated.Status != string(model.ReplicaFileStatusChanged) || updated.Version != 3 {
		t.Fatalf("UpdateFile(changed) = %+v", updated)
	}
	if _, err := svc.UpdateFile(replica.ID, 10, "changed"); !errors.Is(err, ErrInvalidReplicaFileStatus) {
		t.Fatalf("UpdateFile(changed from pending) error = %v, want %v", err, ErrInvalidReplicaFileStatus)
	}
	if _, err := svc.UpdateFile(replica.ID, 11, "error"); !errors.Is(err, ErrInvalidReplicaFileStatus) {
		t.Fatalf("UpdateFile(error) error = %v, want %v", err, ErrInvalidReplicaFileStatus)
	}
}

func TestInventoryServiceReportReplicaFileChanges(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{
		Name:   "photos",
		Status: model.InventoryStatusActive,
		Type:   model.InventoryTypeFolder,
	}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-a", Status: model.NodeStatusOnline, Address: "https://node-a.example"}).Error; err != nil {
		t.Fatalf("Create(node-a) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-b", Status: model.NodeStatusOnline, Address: "https://node-b.example"}).Error; err != nil {
		t.Fatalf("Create(node-b) error = %v", err)
	}

	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/img.jpg",
		Status:      model.InventoryFileStatusActive,
		Size:        100,
		Hash:        "old-hash",
		Version:     3,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC().Add(-time.Minute),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}

	replicaA := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	replicaB := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-b",
		URI:         "/data/b",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replicaA).Error; err != nil {
		t.Fatalf("Create(replicaA) error = %v", err)
	}
	if err := database.Create(replicaB).Error; err != nil {
		t.Fatalf("Create(replicaB) error = %v", err)
	}

	if err := database.Create(&model.ReplicaFile{
		FileID:    file.ID,
		ReplicaID: replicaA.ID,
		Version:   3,
		Status:    model.ReplicaFileStatusSynchronized,
	}).Error; err != nil {
		t.Fatalf("Create(replicaFileA) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    file.ID,
		ReplicaID: replicaB.ID,
		Version:   3,
		Status:    model.ReplicaFileStatusSynchronized,
	}).Error; err != nil {
		t.Fatalf("Create(replicaFileB) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)
	fileID := file.ID
	created := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	modified := time.Now().UTC().Truncate(time.Second)

	if err := svc.ReportFileChanges(replicaA.ID, "node-a", []ReplicaFileChangeInput{
		{
			FileID:       &fileID,
			RelativeURI:  "album/img.jpg",
			FileSize:     200,
			FileHash:     "new-hash",
			CreatedTime:  created,
			ModifiedTime: modified,
		},
	}); err != nil {
		t.Fatalf("ReportFileChanges() error = %v", err)
	}

	var updatedFile model.InventoryFile
	if err := database.First(&updatedFile, file.ID).Error; err != nil {
		t.Fatalf("First(updatedFile) error = %v", err)
	}
	if updatedFile.Version != 4 {
		t.Fatalf("updatedFile.Version = %d, want 4", updatedFile.Version)
	}
	if updatedFile.Size != 200 {
		t.Fatalf("updatedFile.Size = %d, want 200", updatedFile.Size)
	}
	if updatedFile.Hash != "new-hash" {
		t.Fatalf("updatedFile.Hash = %q, want %q", updatedFile.Hash, "new-hash")
	}
	if !updatedFile.Created.Equal(created) {
		t.Fatalf("updatedFile.Created = %s, want %s", updatedFile.Created, created)
	}

	var journal model.FileJournal
	if err := database.First(&journal).Error; err != nil {
		t.Fatalf("First(journal) error = %v", err)
	}
	if journal.FileID != file.ID || journal.ReplicaID != replicaA.ID || journal.Version != 3 {
		t.Fatalf("journal = %+v, want file_id=%d replica_id=%d version=3", journal, file.ID, replicaA.ID)
	}
	if journal.Action != model.FileJournalActionUpdated {
		t.Fatalf("journal.Action = %q, want %q", journal.Action, model.FileJournalActionUpdated)
	}

	var updatedReplicaA model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaA.ID).First(&updatedReplicaA).Error; err != nil {
		t.Fatalf("First(updatedReplicaA) error = %v", err)
	}
	if updatedReplicaA.Version != 4 {
		t.Fatalf("updatedReplicaA.Version = %d, want 4", updatedReplicaA.Version)
	}
	if updatedReplicaA.Status != model.ReplicaFileStatusSynchronized {
		t.Fatalf("updatedReplicaA.Status = %q, want %q", updatedReplicaA.Status, model.ReplicaFileStatusSynchronized)
	}

	var updatedReplicaB model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaB.ID).First(&updatedReplicaB).Error; err != nil {
		t.Fatalf("First(updatedReplicaB) error = %v", err)
	}
	if updatedReplicaB.Version != 3 {
		t.Fatalf("updatedReplicaB.Version = %d, want 3", updatedReplicaB.Version)
	}
	if updatedReplicaB.Status != model.ReplicaFileStatusPending {
		t.Fatalf("updatedReplicaB.Status = %q, want %q", updatedReplicaB.Status, model.ReplicaFileStatusPending)
	}

	var command model.Command
	if err := database.Where("node_id = ? AND type = ?", "node-b", model.NodeCommandTypeReconcileReplica).First(&command).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.SourceReplicaID != replicaA.ID || payload.DestinationReplicaID != replicaB.ID {
		t.Fatalf("payload source/destination = %d/%d, want %d/%d", payload.SourceReplicaID, payload.DestinationReplicaID, replicaA.ID, replicaB.ID)
	}
	if payload.SourceNodeID != "node-a" || payload.SourceNodeAddress != "https://node-a.example" || payload.TransferToken == "" {
		t.Fatalf("payload = %+v, want node-a source with transfer token", payload)
	}
}

func TestInventoryServiceReportReplicaFileChangesCreatesNewFile(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-create.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-a", Status: model.NodeStatusOnline, Address: "https://node-a.example"}).Error; err != nil {
		t.Fatalf("Create(node-a) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-b", Status: model.NodeStatusOnline, Address: "https://node-b.example"}).Error; err != nil {
		t.Fatalf("Create(node-b) error = %v", err)
	}
	replica := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	replicaB := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-b",
		URI:         "/data/b",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}
	if err := database.Create(replicaB).Error; err != nil {
		t.Fatalf("Create(replicaB) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	modified := time.Now().UTC().Truncate(time.Second)

	if err := svc.ReportFileChanges(replica.ID, "node-a", []ReplicaFileChangeInput{
		{
			RelativeURI:  "album/new.jpg",
			FileSize:     123,
			FileHash:     "new-hash",
			CreatedTime:  created,
			ModifiedTime: modified,
		},
	}); err != nil {
		t.Fatalf("ReportFileChanges() error = %v", err)
	}

	var file model.InventoryFile
	if err := database.Where("inventory_id = ? AND relative_uri = ?", inventory.ID, "album/new.jpg").First(&file).Error; err != nil {
		t.Fatalf("First(file) error = %v", err)
	}
	if file.Version != 1 || file.Status != model.InventoryFileStatusActive || file.Size != 123 || file.Hash != "new-hash" {
		t.Fatalf("file = %+v, want version=1 active size=123 hash=new-hash", file)
	}

	var replicaFile model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replica.ID).First(&replicaFile).Error; err != nil {
		t.Fatalf("First(replicaFile) error = %v", err)
	}
	if replicaFile.Version != 1 || replicaFile.Status != model.ReplicaFileStatusSynchronized {
		t.Fatalf("replicaFile = %+v, want version=1 synchronized", replicaFile)
	}

	var pendingReplicaFile model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaB.ID).First(&pendingReplicaFile).Error; err != nil {
		t.Fatalf("First(pendingReplicaFile) error = %v", err)
	}
	if pendingReplicaFile.Version != 0 || pendingReplicaFile.Status != model.ReplicaFileStatusPending {
		t.Fatalf("pendingReplicaFile = %+v, want version=0 pending", pendingReplicaFile)
	}

	var command model.Command
	if err := database.Where("node_id = ? AND type = ?", "node-b", model.NodeCommandTypeReconcileReplica).First(&command).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.SourceReplicaID != replica.ID || payload.DestinationReplicaID != replicaB.ID || payload.TransferToken == "" {
		t.Fatalf("payload = %+v, want source=%d destination=%d with token", payload, replica.ID, replicaB.ID)
	}

	var journal model.FileJournal
	if err := database.First(&journal).Error; err != nil {
		t.Fatalf("First(journal) error = %v", err)
	}
	if journal.FileID != file.ID || journal.Version != 0 || journal.Action != model.FileJournalActionCreated {
		t.Fatalf("journal = %+v, want file_id=%d version=0 action=created", journal, file.ID)
	}
}

func TestInventoryServiceReportReplicaFileChangesIgnoresNoContentChange(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-no-content.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/same.jpg",
		Status:      model.InventoryFileStatusActive,
		Size:        123,
		Hash:        "same-hash",
		Version:     3,
		Created:     time.Date(2026, 5, 21, 10, 0, 0, 0, time.UTC),
		Modified:    time.Date(2026, 5, 21, 11, 0, 0, 0, time.UTC),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	replicaA := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	replicaB := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-b",
		URI:         "/data/b",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replicaA).Error; err != nil {
		t.Fatalf("Create(replicaA) error = %v", err)
	}
	if err := database.Create(replicaB).Error; err != nil {
		t.Fatalf("Create(replicaB) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    file.ID,
		ReplicaID: replicaA.ID,
		Version:   3,
		Status:    model.ReplicaFileStatusSynchronized,
	}).Error; err != nil {
		t.Fatalf("Create(replicaFileA) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{
		FileID:    file.ID,
		ReplicaID: replicaB.ID,
		Version:   2,
		Status:    model.ReplicaFileStatusPending,
	}).Error; err != nil {
		t.Fatalf("Create(replicaFileB) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	if err := svc.ReportFileChanges(replicaB.ID, "node-b", []ReplicaFileChangeInput{
		{
			RelativeURI:  "album/same.jpg",
			FileSize:     123,
			FileHash:     "same-hash",
			CreatedTime:  time.Date(2026, 5, 30, 10, 0, 0, 0, time.UTC),
			ModifiedTime: time.Date(2026, 5, 30, 11, 0, 0, 0, time.UTC),
		},
	}); err != nil {
		t.Fatalf("ReportFileChanges() error = %v", err)
	}

	var updatedFile model.InventoryFile
	if err := database.First(&updatedFile, file.ID).Error; err != nil {
		t.Fatalf("First(updatedFile) error = %v", err)
	}
	if updatedFile.Version != 3 || updatedFile.Size != 123 || updatedFile.Hash != "same-hash" {
		t.Fatalf("updatedFile = %+v, want unchanged version=3 size=123 hash=same-hash", updatedFile)
	}

	var replicaFileB model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaB.ID).First(&replicaFileB).Error; err != nil {
		t.Fatalf("First(replicaFileB) error = %v", err)
	}
	if replicaFileB.Version != 3 || replicaFileB.Status != model.ReplicaFileStatusSynchronized {
		t.Fatalf("replicaFileB = %+v, want version=3 synchronized", replicaFileB)
	}

	var journalCount int64
	if err := database.Model(&model.FileJournal{}).Count(&journalCount).Error; err != nil {
		t.Fatalf("Count(file_journal) error = %v", err)
	}
	if journalCount != 0 {
		t.Fatalf("journalCount = %d, want 0", journalCount)
	}

	var commandCount int64
	if err := database.Model(&model.Command{}).Count(&commandCount).Error; err != nil {
		t.Fatalf("Count(commands) error = %v", err)
	}
	if commandCount != 0 {
		t.Fatalf("commandCount = %d, want 0", commandCount)
	}
}

func TestInventoryServiceReportReplicaFileChangesDeletesFile(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-delete.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-a", Status: model.NodeStatusOnline, Address: "https://node-a.example"}).Error; err != nil {
		t.Fatalf("Create(node-a) error = %v", err)
	}
	if err := database.Create(&model.Node{ID: "node-b", Status: model.NodeStatusOnline, Address: "https://node-b.example"}).Error; err != nil {
		t.Fatalf("Create(node-b) error = %v", err)
	}
	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/delete.jpg",
		Status:      model.InventoryFileStatusActive,
		Size:        123,
		Hash:        "hash",
		Version:     3,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC().Add(-time.Minute),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	replicaA := &model.Replica{InventoryID: inventory.ID, NodeID: "node-a", URI: "/data/a", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	replicaB := &model.Replica{InventoryID: inventory.ID, NodeID: "node-b", URI: "/data/b", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	if err := database.Create(replicaA).Error; err != nil {
		t.Fatalf("Create(replicaA) error = %v", err)
	}
	if err := database.Create(replicaB).Error; err != nil {
		t.Fatalf("Create(replicaB) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{FileID: file.ID, ReplicaID: replicaA.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized}).Error; err != nil {
		t.Fatalf("Create(replicaFileA) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{FileID: file.ID, ReplicaID: replicaB.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized}).Error; err != nil {
		t.Fatalf("Create(replicaFileB) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)

	fileID := file.ID
	if err := svc.ReportFileChanges(replicaA.ID, "node-a", []ReplicaFileChangeInput{
		{FileID: &fileID, Action: string(model.ReplicaFileActionDeleted), RelativeURI: "album/delete.jpg"},
	}); err != nil {
		t.Fatalf("ReportFileChanges(delete) error = %v", err)
	}

	var deletedFile model.InventoryFile
	if err := database.First(&deletedFile, file.ID).Error; err != nil {
		t.Fatalf("First(deletedFile) error = %v", err)
	}
	if deletedFile.Status != model.InventoryFileStatusDeleted || deletedFile.Version != 4 {
		t.Fatalf("deletedFile status/version = %s/%d, want deleted/4", deletedFile.Status, deletedFile.Version)
	}

	var replicaFileA model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaA.ID).First(&replicaFileA).Error; err != nil {
		t.Fatalf("First(replicaFileA) error = %v", err)
	}
	if replicaFileA.Version != 4 || replicaFileA.Status != model.ReplicaFileStatusSynchronized {
		t.Fatalf("replicaFileA = %+v, want version=4 synchronized", replicaFileA)
	}

	var replicaFileB model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, replicaB.ID).First(&replicaFileB).Error; err != nil {
		t.Fatalf("First(replicaFileB) error = %v", err)
	}
	if replicaFileB.Version != 3 || replicaFileB.Status != model.ReplicaFileStatusPending {
		t.Fatalf("replicaFileB = %+v, want version=3 pending", replicaFileB)
	}

	var journal model.FileJournal
	if err := database.First(&journal).Error; err != nil {
		t.Fatalf("First(journal) error = %v", err)
	}
	if journal.Action != model.FileJournalActionDeleted || journal.Version != 3 || journal.ReplicaID != replicaA.ID {
		t.Fatalf("journal = %+v, want deleted version=3 replica=%d", journal, replicaA.ID)
	}

	var command model.Command
	if err := database.Where("node_id = ? AND type = ?", "node-b", model.NodeCommandTypeReconcileReplica).First(&command).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.SourceReplicaID != replicaA.ID || payload.DestinationReplicaID != replicaB.ID || payload.TransferToken == "" {
		t.Fatalf("payload = %+v, want source=%d destination=%d with token", payload, replicaA.ID, replicaB.ID)
	}

	if err := svc.ReportFileChanges(replicaA.ID, "node-a", []ReplicaFileChangeInput{
		{FileID: &fileID, Action: string(model.ReplicaFileActionDeleted), RelativeURI: "album/delete.jpg"},
	}); err != nil {
		t.Fatalf("ReportFileChanges(repeated delete) error = %v", err)
	}

	var journalCount int64
	if err := database.Model(&model.FileJournal{}).Count(&journalCount).Error; err != nil {
		t.Fatalf("Count(journal) error = %v", err)
	}
	if journalCount != 1 {
		t.Fatalf("journalCount = %d, want 1", journalCount)
	}
	var commandCount int64
	if err := database.Model(&model.Command{}).Count(&commandCount).Error; err != nil {
		t.Fatalf("Count(command) error = %v", err)
	}
	if commandCount != 1 {
		t.Fatalf("commandCount = %d, want 1", commandCount)
	}
}

func TestReplicaServiceReportFileChangesIgnoresUnsynchronizedReplicaDelete(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-unsync-delete.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "Photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/delete.jpg",
		Status:      model.InventoryFileStatusActive,
		Size:        123,
		Hash:        "hash",
		Version:     3,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC().Add(-time.Minute),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	sourceReplica := &model.Replica{InventoryID: inventory.ID, NodeID: "node-a", URI: "/data/a", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeFilesystem}
	pendingReplica := &model.Replica{InventoryID: inventory.ID, NodeID: "node-b", URI: "s3://bucket/photos", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeStorage}
	if err := database.Create(sourceReplica).Error; err != nil {
		t.Fatalf("Create(sourceReplica) error = %v", err)
	}
	if err := database.Create(pendingReplica).Error; err != nil {
		t.Fatalf("Create(pendingReplica) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{FileID: file.ID, ReplicaID: sourceReplica.ID, Version: 3, Status: model.ReplicaFileStatusSynchronized}).Error; err != nil {
		t.Fatalf("Create(sourceReplicaFile) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{FileID: file.ID, ReplicaID: pendingReplica.ID, Version: 0, Status: model.ReplicaFileStatusPending}).Error; err != nil {
		t.Fatalf("Create(pendingReplicaFile) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)

	fileID := file.ID
	if err := svc.ReportFileChanges(pendingReplica.ID, "node-b", []ReplicaFileChangeInput{
		{FileID: &fileID, Action: string(model.ReplicaFileActionDeleted), RelativeURI: "album/delete.jpg"},
	}); err != nil {
		t.Fatalf("ReportFileChanges(delete) error = %v", err)
	}

	var unchangedFile model.InventoryFile
	if err := database.First(&unchangedFile, file.ID).Error; err != nil {
		t.Fatalf("First(unchangedFile) error = %v", err)
	}
	if unchangedFile.Status != model.InventoryFileStatusActive || unchangedFile.Version != 3 {
		t.Fatalf("unchangedFile status/version = %s/%d, want active/3", unchangedFile.Status, unchangedFile.Version)
	}

	var sourceReplicaFile model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, sourceReplica.ID).First(&sourceReplicaFile).Error; err != nil {
		t.Fatalf("First(sourceReplicaFile) error = %v", err)
	}
	if sourceReplicaFile.Status != model.ReplicaFileStatusSynchronized || sourceReplicaFile.Version != 3 {
		t.Fatalf("sourceReplicaFile = %+v, want version=3 synchronized", sourceReplicaFile)
	}

	var journalCount int64
	if err := database.Model(&model.FileJournal{}).Count(&journalCount).Error; err != nil {
		t.Fatalf("Count(journal) error = %v", err)
	}
	if journalCount != 0 {
		t.Fatalf("journalCount = %d, want 0", journalCount)
	}
	var commandCount int64
	if err := database.Model(&model.Command{}).Count(&commandCount).Error; err != nil {
		t.Fatalf("Count(command) error = %v", err)
	}
	if commandCount != 0 {
		t.Fatalf("commandCount = %d, want 0", commandCount)
	}
}

func TestReplicaServiceReportFileChangesIgnoresUnsynchronizedReplicaUpdate(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-unsync-update.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "Photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/update.jpg",
		Status:      model.InventoryFileStatusActive,
		Size:        123,
		Hash:        "old-hash",
		Version:     3,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC().Add(-time.Minute),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	pendingReplica := &model.Replica{InventoryID: inventory.ID, NodeID: "node-b", URI: "s3://bucket/photos", Status: model.ReplicaStatusActive, Type: model.ReplicaTypeStorage}
	if err := database.Create(pendingReplica).Error; err != nil {
		t.Fatalf("Create(pendingReplica) error = %v", err)
	}
	if err := database.Create(&model.ReplicaFile{FileID: file.ID, ReplicaID: pendingReplica.ID, Version: 0, Status: model.ReplicaFileStatusPending}).Error; err != nil {
		t.Fatalf("Create(pendingReplicaFile) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)

	fileID := file.ID
	created := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	modified := time.Now().UTC().Truncate(time.Second)
	if err := svc.ReportFileChanges(pendingReplica.ID, "node-b", []ReplicaFileChangeInput{
		{
			FileID:       &fileID,
			RelativeURI:  "album/update.jpg",
			FileSize:     456,
			FileHash:     "new-hash",
			CreatedTime:  created,
			ModifiedTime: modified,
		},
	}); err != nil {
		t.Fatalf("ReportFileChanges(update) error = %v", err)
	}

	var unchangedFile model.InventoryFile
	if err := database.First(&unchangedFile, file.ID).Error; err != nil {
		t.Fatalf("First(unchangedFile) error = %v", err)
	}
	if unchangedFile.Version != 3 || unchangedFile.Size != 123 || unchangedFile.Hash != "old-hash" {
		t.Fatalf("unchangedFile version/size/hash = %d/%d/%q, want 3/123/old-hash", unchangedFile.Version, unchangedFile.Size, unchangedFile.Hash)
	}

	var journalCount int64
	if err := database.Model(&model.FileJournal{}).Count(&journalCount).Error; err != nil {
		t.Fatalf("Count(journal) error = %v", err)
	}
	if journalCount != 0 {
		t.Fatalf("journalCount = %d, want 0", journalCount)
	}
}

func TestInventoryServiceReportReplicaFileChangesRestoresDeletedFileByRelativeURI(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-restore.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "album/restored.jpg",
		Status:      model.InventoryFileStatusDeleted,
		Size:        10,
		Hash:        "old-hash",
		Version:     5,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC().Add(-time.Minute),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	replica := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	if err := svc.ReportFileChanges(replica.ID, "node-a", []ReplicaFileChangeInput{
		{
			RelativeURI:  "album/restored.jpg",
			FileSize:     20,
			FileHash:     "restored-hash",
			CreatedTime:  time.Now().UTC().Add(-time.Hour),
			ModifiedTime: time.Now().UTC(),
		},
	}); err != nil {
		t.Fatalf("ReportFileChanges() error = %v", err)
	}

	var updatedFile model.InventoryFile
	if err := database.First(&updatedFile, file.ID).Error; err != nil {
		t.Fatalf("First(updatedFile) error = %v", err)
	}
	if updatedFile.Status != model.InventoryFileStatusActive || updatedFile.Version != 6 {
		t.Fatalf("updatedFile status/version = %s/%d, want active/6", updatedFile.Status, updatedFile.Version)
	}

	var journal model.FileJournal
	if err := database.First(&journal).Error; err != nil {
		t.Fatalf("First(journal) error = %v", err)
	}
	if journal.FileID != file.ID || journal.Version != 5 || journal.Action != model.FileJournalActionRestored {
		t.Fatalf("journal = %+v, want file_id=%d version=5 action=restored", journal, file.ID)
	}
}

func TestInventoryServiceReportReplicaFileChangesRejectsInvalidFileReferences(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-invalid.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventoryA := &model.Inventory{Name: "a", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	inventoryB := &model.Inventory{Name: "b", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventoryA).Error; err != nil {
		t.Fatalf("Create(inventoryA) error = %v", err)
	}
	if err := database.Create(inventoryB).Error; err != nil {
		t.Fatalf("Create(inventoryB) error = %v", err)
	}
	fileA := &model.InventoryFile{
		InventoryID: inventoryA.ID,
		RelativeURI: "same.jpg",
		Status:      model.InventoryFileStatusActive,
		Version:     1,
	}
	fileB := &model.InventoryFile{
		InventoryID: inventoryB.ID,
		RelativeURI: "foreign.jpg",
		Status:      model.InventoryFileStatusActive,
		Version:     1,
	}
	if err := database.Create(fileA).Error; err != nil {
		t.Fatalf("Create(fileA) error = %v", err)
	}
	if err := database.Create(fileB).Error; err != nil {
		t.Fatalf("Create(fileB) error = %v", err)
	}
	replica := &model.Replica{
		InventoryID: inventoryA.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(replica).Error; err != nil {
		t.Fatalf("Create(replica) error = %v", err)
	}

	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database))
	now := time.Now().UTC()

	foreignID := fileB.ID
	if err := svc.ReportFileChanges(replica.ID, "node-a", []ReplicaFileChangeInput{
		{FileID: &foreignID, RelativeURI: "foreign.jpg", FileSize: 1, FileHash: "hash", CreatedTime: now, ModifiedTime: now},
	}); err != ErrInvalidReplicaFileUpdate {
		t.Fatalf("ReportFileChanges(foreign file) error = %v, want %v", err, ErrInvalidReplicaFileUpdate)
	}

	fileAID := fileA.ID
	if err := svc.ReportFileChanges(replica.ID, "node-a", []ReplicaFileChangeInput{
		{FileID: &fileAID, RelativeURI: "different.jpg", FileSize: 1, FileHash: "hash", CreatedTime: now, ModifiedTime: now},
	}); err != ErrInvalidReplicaFileUpdate {
		t.Fatalf("ReportFileChanges(uri mismatch) error = %v, want %v", err, ErrInvalidReplicaFileUpdate)
	}

	if err := svc.ReportFileChanges(replica.ID, "node-a", []ReplicaFileChangeInput{
		{RelativeURI: "same.jpg", FileSize: 1, FileHash: "hash", CreatedTime: now, ModifiedTime: now},
	}); err != ErrInvalidReplicaFileUpdate {
		t.Fatalf("ReportFileChanges(active duplicate) error = %v, want %v", err, ErrInvalidReplicaFileUpdate)
	}
}

func TestReplicaServiceReportFileChangesRepairsDownstreamReplica(t *testing.T) {
	database, err := db.Open(config.DatabaseConfig{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "replica-file-report-downstream.db"),
	})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	if err := db.AutoMigrate(database); err != nil {
		t.Fatalf("db.AutoMigrate() error = %v", err)
	}

	inventory := &model.Inventory{Name: "photos", Status: model.InventoryStatusActive, Type: model.InventoryTypeFolder}
	if err := database.Create(inventory).Error; err != nil {
		t.Fatalf("Create(inventory) error = %v", err)
	}
	if err := database.Create(&[]model.Node{
		{ID: "node-a", Status: model.NodeStatusOnline, Address: "https://node-a.example"},
		{ID: "node-b", Status: model.NodeStatusOnline, Address: "https://node-b.example"},
	}).Error; err != nil {
		t.Fatalf("Create(nodes) error = %v", err)
	}
	upstream := &model.Replica{
		InventoryID: inventory.ID,
		NodeID:      "node-a",
		URI:         "/data/a",
		Status:      model.ReplicaStatusActive,
		Type:        model.ReplicaTypeFilesystem,
	}
	if err := database.Create(upstream).Error; err != nil {
		t.Fatalf("Create(upstream) error = %v", err)
	}
	downstream := &model.Replica{
		InventoryID:       inventory.ID,
		NodeID:            "node-b",
		URI:               "/data/b",
		Status:            model.ReplicaStatusActive,
		Type:              model.ReplicaTypeFilesystem,
		UpstreamReplicaID: &upstream.ID,
	}
	if err := database.Create(downstream).Error; err != nil {
		t.Fatalf("Create(downstream) error = %v", err)
	}

	file := &model.InventoryFile{
		InventoryID: inventory.ID,
		RelativeURI: "file.txt",
		Status:      model.InventoryFileStatusActive,
		Size:        4,
		Hash:        "upstream-hash",
		Version:     7,
		Created:     time.Now().UTC().Add(-time.Hour),
		Modified:    time.Now().UTC(),
	}
	if err := database.Create(file).Error; err != nil {
		t.Fatalf("Create(file) error = %v", err)
	}
	if err := database.Create(&[]model.ReplicaFile{
		{FileID: file.ID, ReplicaID: upstream.ID, Version: 7, Status: model.ReplicaFileStatusSynchronized},
		{FileID: file.ID, ReplicaID: downstream.ID, Version: 7, Status: model.ReplicaFileStatusSynchronized},
	}).Error; err != nil {
		t.Fatalf("Create(replicaFiles) error = %v", err)
	}

	settingService := NewSettingService(repository.NewSettingRepository(database))
	if err := settingService.EnsureTransferKeys(); err != nil {
		t.Fatalf("EnsureTransferKeys() error = %v", err)
	}
	nodeService := NewNodeService(repository.NewNodeRepository(database), repository.NewNodeCommandRepository(database))
	svc := NewReplicaService(repository.NewReplicaRepository(database), repository.NewInventoryRepository(database), nodeService, settingService)
	now := time.Now().UTC()
	fileID := file.ID
	err = svc.ReportFileChanges(downstream.ID, "node-b", []ReplicaFileChangeInput{
		{FileID: &fileID, Action: string(model.ReplicaFileActionUpdated), RelativeURI: "file.txt", FileSizeSet: true, FileSize: 7, FileHashSet: true, FileHash: "local-hash", CreatedTimeSet: true, CreatedTime: now, ModifiedTimeSet: true, ModifiedTime: now},
		{Action: string(model.ReplicaFileActionCreated), RelativeURI: "unknown.txt", FileSizeSet: true, FileSize: 1, FileHashSet: true, FileHash: "unknown-hash", CreatedTimeSet: true, CreatedTime: now, ModifiedTimeSet: true, ModifiedTime: now},
	})
	if err != nil {
		t.Fatalf("ReportFileChanges(downstream) error = %v", err)
	}

	var unchangedFile model.InventoryFile
	if err := database.First(&unchangedFile, file.ID).Error; err != nil {
		t.Fatalf("First(inventoryFile) error = %v", err)
	}
	if unchangedFile.Version != 7 || unchangedFile.Hash != "upstream-hash" || unchangedFile.Size != 4 {
		t.Fatalf("inventoryFile = %+v, want unchanged version/content", unchangedFile)
	}
	var journalCount int64
	if err := database.Model(&model.FileJournal{}).Count(&journalCount).Error; err != nil {
		t.Fatalf("Count(fileJournal) error = %v", err)
	}
	if journalCount != 0 {
		t.Fatalf("journalCount = %d, want 0", journalCount)
	}

	var downstreamFile model.ReplicaFile
	if err := database.Where("file_id = ? AND replica_id = ?", file.ID, downstream.ID).First(&downstreamFile).Error; err != nil {
		t.Fatalf("First(downstreamFile) error = %v", err)
	}
	if downstreamFile.Status != model.ReplicaFileStatusPending || downstreamFile.Version != 7 {
		t.Fatalf("downstreamFile = %+v, want pending version 7", downstreamFile)
	}

	var command model.Command
	if err := database.Where("node_id = ? AND type = ?", "node-b", model.NodeCommandTypeReconcileReplica).First(&command).Error; err != nil {
		t.Fatalf("First(command) error = %v", err)
	}
	var payload ReconcileReplicaCommandPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(command.Payload) error = %v", err)
	}
	if payload.SourceReplicaID != upstream.ID || payload.DestinationReplicaID != downstream.ID {
		t.Fatalf("payload source/destination = %d/%d, want %d/%d", payload.SourceReplicaID, payload.DestinationReplicaID, upstream.ID, downstream.ID)
	}
	if len(payload.DeleteRelativeURIs) != 1 || payload.DeleteRelativeURIs[0] != "unknown.txt" {
		t.Fatalf("payload.DeleteRelativeURIs = %v, want [unknown.txt]", payload.DeleteRelativeURIs)
	}

	if err := svc.ReportFileChanges(downstream.ID, "node-b", []ReplicaFileChangeInput{
		{FileID: &fileID, Action: string(model.ReplicaFileActionUpdated), RelativeURI: "file.txt", FileSizeSet: true, FileSize: 4, FileHashSet: true, FileHash: "upstream-hash", CreatedTimeSet: true, CreatedTime: now, ModifiedTimeSet: true, ModifiedTime: now},
	}); err != nil {
		t.Fatalf("ReportFileChanges(matching downstream content) error = %v", err)
	}
	var commandCount int64
	if err := database.Model(&model.Command{}).Count(&commandCount).Error; err != nil {
		t.Fatalf("Count(commands) error = %v", err)
	}
	if commandCount != 1 {
		t.Fatalf("commandCount = %d, want 1", commandCount)
	}
}

func TestSFTPFileSetURIs(t *testing.T) {
	root, files, err := resolveFileSetURIs([]string{"sftp://backup@HOST/album/a.jpg", "sftp://backup@host:22/album/sub/b.jpg"})
	if err != nil || root != "sftp://backup@host:22/album" || !reflect.DeepEqual(files, []string{"a.jpg", "sub/b.jpg"}) {
		t.Fatalf("%q %v %v", root, files, err)
	}
	for _, values := range [][]string{
		{"sftp://host/a", "sftp://other/b"},
		{"sftp://a@host/a", "sftp://b@host/b"},
		{"sftp://host/a", "sftp://host:2222/b"},
		{"sftp://host/a", "s3://bucket/b"},
		{"sftp://host/a", "sftp://host:22/a"},
	} {
		if _, _, err := resolveFileSetURIs(values); err == nil {
			t.Fatalf("accepted %v", values)
		}
	}
}
