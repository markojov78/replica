package repository

import (
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"replica/internal/metadata"
	"replica/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ReplicaRepository struct {
	db *gorm.DB
}

func NewReplicaRepository(db *gorm.DB) *ReplicaRepository {
	return &ReplicaRepository{db: db}
}

func (r *ReplicaRepository) WithTx(tx *gorm.DB) *ReplicaRepository {
	return &ReplicaRepository{db: tx}
}

type ReplicaFileUpdate struct {
	FileID       *uint
	Action       model.ReplicaFileAction
	RelativeURI  string
	FileSize     int64
	FileHash     string
	CreatedTime  time.Time
	ModifiedTime time.Time
	// ShareID adds a created file to a subset share after it becomes authoritative.
	ShareID *uint
	// Metadata is viewer metadata extracted from the reported content.
	Metadata []metadata.Entry
}

var (
	ErrInvalidReplicaFileUpdate = errors.New("invalid replica file update")
	ErrReplicaFileVersionStale  = errors.New("replica file version is stale")
)

type ReplicaInventoryFile struct {
	FileID           uint
	ReplicaID        uint
	InventoryID      uint
	RelativeURI      string
	Size             int64
	Hash             string
	InventoryStatus  string
	InventoryVersion uint
	ReplicaStatus    string
	ReplicaVersion   uint
	Created          time.Time
	Modified         time.Time
	Metadata         map[string]string `gorm:"-"`
}

type ReconcileSource struct {
	ReplicaID     uint
	NodeID        string
	NodeAddress   string
	NewestVersion uint
}

type ReconcilePayloadBuilder func(destination model.Replica, source ReconcileSource, deleteRelativeURIs []string) (json.RawMessage, error)

func (r *ReplicaRepository) List() ([]model.Replica, error) {
	var replicas []model.Replica
	err := r.db.Order("id asc").Find(&replicas).Error
	return replicas, err
}

func (r *ReplicaRepository) Create(replica *model.Replica) error {
	return r.db.Create(replica).Error
}

func (r *ReplicaRepository) CreateWithPendingFiles(replica *model.Replica, command, refreshCommand *model.Command, payloadBuilders ...ReconcilePayloadBuilder) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(replica).Error; err != nil {
			return err
		}

		var files []model.InventoryFile
		if err := tx.Where("inventory_id = ?", replica.InventoryID).Order("id asc").Find(&files).Error; err != nil {
			return err
		}

		replicaFiles := make([]model.ReplicaFile, 0, len(files))
		for _, file := range files {
			replicaFiles = append(replicaFiles, model.ReplicaFile{
				FileID:    file.ID,
				ReplicaID: replica.ID,
				Version:   0,
				Status:    model.ReplicaFileStatusPending,
			})
		}
		if len(replicaFiles) > 0 {
			if err := tx.Create(&replicaFiles).Error; err != nil {
				return err
			}
		}

		if command != nil {
			command.NodeID = replica.NodeID
			if command.Type == model.NodeCommandTypeReconcileReplica {
				if len(payloadBuilders) > 0 {
					created, err := r.createReconcileCommand(tx, *replica, payloadBuilders[0], nil)
					if err != nil {
						return err
					}
					*command = created
				} else {
					if len(command.Payload) == 0 {
						payload, err := json.Marshal(struct {
							DestinationReplicaID uint `json:"destination_replica_id"`
						}{
							DestinationReplicaID: replica.ID,
						})
						if err != nil {
							return err
						}
						command.Payload = payload
					}
					if err := tx.Create(command).Error; err != nil {
						return err
					}
				}
			} else {
				if len(command.Payload) == 0 {
					command.Payload = []byte("{}")
				}
				if err := tx.Create(command).Error; err != nil {
					return err
				}
			}
		}

		if refreshCommand == nil {
			return nil
		}
		refreshCommand.NodeID = replica.NodeID
		if len(refreshCommand.Payload) == 0 {
			refreshCommand.Payload = []byte("{}")
		}
		return tx.Create(refreshCommand).Error
	})
}

func (r *ReplicaRepository) EnsureReconcileCommandsForNode(nodeID string, payloadBuilder ReconcilePayloadBuilder) ([]model.Command, error) {
	var created []model.Command
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var destinations []model.Replica
		if err := tx.
			Table("replicas").
			Select("replicas.*").
			Joins("JOIN replica_files ON replica_files.replica_id = replicas.id").
			Where("replicas.node_id = ? AND replicas.status = ? AND replica_files.status = ?", nodeID, model.ReplicaStatusActive, model.ReplicaFileStatusPending).
			Group("replicas.id").
			Order("replicas.id ASC").
			Find(&destinations).Error; err != nil {
			return err
		}

		var pendingCommands []model.Command
		if err := tx.
			Where("node_id = ? AND type = ? AND status = ?", nodeID, model.NodeCommandTypeReconcileReplica, model.NodeCommandStatusPending).
			Find(&pendingCommands).Error; err != nil {
			return err
		}
		pendingDestinations := make(map[uint]struct{}, len(pendingCommands))
		for _, command := range pendingCommands {
			var payload struct {
				DestinationReplicaID uint `json:"destination_replica_id"`
			}
			if err := json.Unmarshal(command.Payload, &payload); err != nil || payload.DestinationReplicaID == 0 {
				log.Printf("ignoring pending reconcile_replica command with invalid payload command_id=%d", command.ID)
				continue
			}
			pendingDestinations[payload.DestinationReplicaID] = struct{}{}
		}

		for _, destination := range destinations {
			if _, exists := pendingDestinations[destination.ID]; exists {
				continue
			}
			source, err := r.selectReconcileSource(tx, destination)
			if err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}

				upstream := any(nil)
				if destination.UpstreamReplicaID != nil {
					upstream = *destination.UpstreamReplicaID
				}
				log.Printf("error creating reconcile_replica command: no synchronization source destination_replica_id=%d node_id=%s inventory_id=%d upstream_replica_id=%v", destination.ID, destination.NodeID, destination.InventoryID, upstream)
				continue
			}
			command, err := r.createReconcileCommandWithSource(tx, destination, source, payloadBuilder, nil)
			if err != nil {
				return err
			}
			created = append(created, command)
		}
		return nil
	})
	return created, err
}

func (r *ReplicaRepository) createReconcileCommand(tx *gorm.DB, destination model.Replica, payloadBuilder ReconcilePayloadBuilder, deleteRelativeURIs []string) (model.Command, error) {
	source, err := r.selectReconcileSource(tx, destination)
	if err != nil {
		return model.Command{}, err
	}
	return r.createReconcileCommandWithSource(tx, destination, source, payloadBuilder, deleteRelativeURIs)
}

func (r *ReplicaRepository) createReconcileCommandWithSource(tx *gorm.DB, destination model.Replica, source ReconcileSource, payloadBuilder ReconcilePayloadBuilder, deleteRelativeURIs []string) (model.Command, error) {
	payload, err := payloadBuilder(destination, source, deleteRelativeURIs)
	if err != nil {
		return model.Command{}, err
	}
	command := model.Command{
		NodeID:  destination.NodeID,
		Type:    model.NodeCommandTypeReconcileReplica,
		Status:  model.NodeCommandStatusPending,
		Payload: payload,
	}
	now := time.Now().UTC()
	command.CreatedAt = now
	command.UpdatedAt = now
	if err := tx.Create(&command).Error; err != nil {
		return model.Command{}, err
	}
	return command, nil
}

func (r *ReplicaRepository) selectReconcileSource(tx *gorm.DB, destination model.Replica) (ReconcileSource, error) {
	if destination.UpstreamReplicaID != nil {
		var source ReconcileSource
		err := tx.
			Table("replicas").
			Select("replicas.id AS replica_id, replicas.node_id AS node_id, nodes.address AS node_address").
			Joins("JOIN nodes ON nodes.id = replicas.node_id").
			Where("replicas.id = ?", *destination.UpstreamReplicaID).
			Scan(&source).Error
		if err != nil {
			return ReconcileSource{}, err
		}
		if source.ReplicaID == 0 {
			return ReconcileSource{}, gorm.ErrRecordNotFound
		}
		return source, nil
	}

	var pendingCount int64
	if err := tx.Model(&model.ReplicaFile{}).
		Where("replica_id = ? AND status = ?", destination.ID, model.ReplicaFileStatusPending).
		Count(&pendingCount).Error; err != nil {
		return ReconcileSource{}, err
	}
	if pendingCount == 0 {
		return ReconcileSource{}, gorm.ErrRecordNotFound
	}

	source, err := r.selectMultiDirectionalReconcileSource(tx, destination, pendingCount, true)
	if err == nil {
		return source, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return ReconcileSource{}, err
	}
	return r.selectMultiDirectionalReconcileSource(tx, destination, pendingCount, false)
}

func (r *ReplicaRepository) selectMultiDirectionalReconcileSource(tx *gorm.DB, destination model.Replica, pendingCount int64, sameNode bool) (ReconcileSource, error) {
	var source ReconcileSource
	query := tx.
		Table("replicas AS candidate").
		Select(`
			candidate.id AS replica_id,
			candidate.node_id AS node_id,
			nodes.address AS node_address,
			MAX(source_files.version) AS newest_version
		`).
		Joins("JOIN nodes ON nodes.id = candidate.node_id").
		Joins("JOIN replica_files AS source_files ON source_files.replica_id = candidate.id").
		Joins("JOIN replica_files AS destination_files ON destination_files.file_id = source_files.file_id AND destination_files.replica_id = ?", destination.ID).
		Joins("JOIN inventory_files ON inventory_files.id = source_files.file_id").
		Where("candidate.inventory_id = ?", destination.InventoryID).
		Where("candidate.upstream_replica_id IS NULL").
		Where("candidate.id <> ?", destination.ID).
		Where("candidate.status = ?", model.ReplicaStatusActive).
		Where("destination_files.status = ?", model.ReplicaFileStatusPending).
		Where("source_files.status = ?", model.ReplicaFileStatusSynchronized).
		Where("source_files.version = inventory_files.version").
		Group("candidate.id, candidate.node_id, nodes.address, nodes.last_seen").
		Having("COUNT(DISTINCT source_files.file_id) = ?", pendingCount)
	if sameNode {
		query = query.
			Where("candidate.node_id = ?", destination.NodeID).
			Order("MAX(source_files.version) DESC")
	} else {
		query = query.
			Where("candidate.node_id <> ?", destination.NodeID).
			Order("nodes.last_seen DESC")
	}
	err := query.
		Order("candidate.id ASC").
		Limit(1).
		Scan(&source).Error
	if err != nil {
		return ReconcileSource{}, err
	}
	if source.ReplicaID == 0 {
		return ReconcileSource{}, gorm.ErrRecordNotFound
	}
	return source, nil
}

func (r *ReplicaRepository) FindByID(id uint) (*model.Replica, error) {
	var replica model.Replica
	if err := r.db.Preload("Inventory").First(&replica, id).Error; err != nil {
		return nil, err
	}
	return &replica, nil
}

func (r *ReplicaRepository) ListActive() ([]model.Replica, error) {
	return listActiveReplicas(r.db)
}

func listActiveReplicas(db *gorm.DB) ([]model.Replica, error) {
	var replicas []model.Replica
	err := db.Where("status = ?", model.ReplicaStatusActive).Order("id asc").Find(&replicas).Error
	return replicas, err
}

func (r *ReplicaRepository) HasActiveShares(replicaID uint) (bool, error) {
	var count int64
	if err := r.db.Model(&model.Share{}).
		Where("replica_id = ? AND status <> ?", replicaID, model.ShareStatusDeleted).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *ReplicaRepository) FindFileByID(replicaID, fileID uint) (*model.ReplicaFile, error) {
	var file model.ReplicaFile
	if err := r.db.Where("replica_id = ? AND file_id = ?", replicaID, fileID).First(&file).Error; err != nil {
		return nil, err
	}
	return &file, nil
}

type ReplicaListFilter struct {
	InventoryID *uint
	NodeID      string
	URIPrefix   string
	Status      string
}

type ReplicaFileListFilter struct {
	Status  string
	Version *uint
	Order   string
}

func (r *ReplicaRepository) ListFiltered(filter ReplicaListFilter) ([]model.Replica, error) {
	var replicas []model.Replica
	query := r.db.Preload("Inventory").Order("id asc")
	if filter.InventoryID != nil {
		query = query.Where("inventory_id = ?", *filter.InventoryID)
	}
	if strings.TrimSpace(filter.NodeID) != "" {
		query = query.Where("node_id = ?", strings.TrimSpace(filter.NodeID))
	}
	if strings.TrimSpace(filter.URIPrefix) != "" {
		query = query.Where("uri LIKE ?", strings.TrimSpace(filter.URIPrefix)+"%")
	}
	if strings.TrimSpace(filter.Status) != "" {
		query = query.Where("status = ?", strings.TrimSpace(filter.Status))
	}

	err := query.Find(&replicas).Error
	return replicas, err
}

func (r *ReplicaRepository) ListByNodeID(nodeID string) ([]model.Replica, error) {
	var replicas []model.Replica
	err := r.db.Where("node_id = ?", strings.TrimSpace(nodeID)).Order("id asc").Find(&replicas).Error
	return replicas, err
}

func (r *ReplicaRepository) ListPage(page, perPage int, filter ReplicaListFilter) ([]model.Replica, int64, error) {
	query := r.db.Model(&model.Replica{})
	if filter.InventoryID != nil {
		query = query.Where("inventory_id = ?", *filter.InventoryID)
	}
	if strings.TrimSpace(filter.NodeID) != "" {
		query = query.Where("node_id = ?", strings.TrimSpace(filter.NodeID))
	}
	if strings.TrimSpace(filter.URIPrefix) != "" {
		query = query.Where("uri LIKE ?", strings.TrimSpace(filter.URIPrefix)+"%")
	}
	if strings.TrimSpace(filter.Status) != "" {
		query = query.Where("status = ?", strings.TrimSpace(filter.Status))
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var replicas []model.Replica
	err := r.db.
		Preload("Inventory").
		Scopes(func(tx *gorm.DB) *gorm.DB {
			if filter.InventoryID != nil {
				tx = tx.Where("inventory_id = ?", *filter.InventoryID)
			}
			if strings.TrimSpace(filter.NodeID) != "" {
				tx = tx.Where("node_id = ?", strings.TrimSpace(filter.NodeID))
			}
			if strings.TrimSpace(filter.URIPrefix) != "" {
				tx = tx.Where("uri LIKE ?", strings.TrimSpace(filter.URIPrefix)+"%")
			}
			if strings.TrimSpace(filter.Status) != "" {
				tx = tx.Where("status = ?", strings.TrimSpace(filter.Status))
			}
			return tx
		}).
		Order("id asc").
		Limit(perPage).
		Offset((page - 1) * perPage).
		Find(&replicas).Error
	if err != nil {
		return nil, 0, err
	}

	return replicas, total, nil
}

func (r *ReplicaRepository) ReplicaFileStatusCounts(replicaIDs []uint) (map[uint]map[model.ReplicaFileStatus]int64, error) {
	counts := make(map[uint]map[model.ReplicaFileStatus]int64, len(replicaIDs))
	if len(replicaIDs) == 0 {
		return counts, nil
	}

	var rows []struct {
		ReplicaID uint
		Status    model.ReplicaFileStatus
		Count     int64
	}
	if err := r.db.
		Model(&model.ReplicaFile{}).
		Select("replica_id, status, count(*) AS count").
		Where("replica_id IN ?", replicaIDs).
		Group("replica_id, status").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, row := range rows {
		if counts[row.ReplicaID] == nil {
			counts[row.ReplicaID] = make(map[model.ReplicaFileStatus]int64)
		}
		counts[row.ReplicaID][row.Status] = row.Count
	}
	return counts, nil
}

func (r *ReplicaRepository) ListFiles(replicaID uint, page, perPage int, filter ReplicaFileListFilter) ([]model.ReplicaFile, int64, error) {
	query := r.db.Model(&model.ReplicaFile{}).Where("replica_id = ?", replicaID)
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.Version != nil {
		query = query.Where("version = ?", *filter.Version)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var files []model.ReplicaFile
	err := r.db.
		Where("replica_id = ?", replicaID).
		Scopes(func(tx *gorm.DB) *gorm.DB {
			if filter.Status != "" {
				tx = tx.Where("status = ?", filter.Status)
			}
			if filter.Version != nil {
				tx = tx.Where("version = ?", *filter.Version)
			}
			return tx
		}).
		Order("file_id " + filter.Order).
		Limit(perPage).
		Offset((page - 1) * perPage).
		Find(&files).Error
	if err != nil {
		return nil, 0, err
	}

	return files, total, nil
}

func (r *ReplicaRepository) ListInventoryFiles(replicaID uint, filters ...ReplicaFileListFilter) ([]ReplicaInventoryFile, error) {
	var filter ReplicaFileListFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	var files []ReplicaInventoryFile
	query := r.db.
		Table("replica_files").
		Select(`
			replica_files.file_id AS file_id,
			replica_files.replica_id AS replica_id,
			inventory_files.inventory_id AS inventory_id,
			inventory_files.relative_uri AS relative_uri,
			inventory_files.size AS size,
			inventory_files.hash AS hash,
			inventory_files.status AS inventory_status,
			inventory_files.version AS inventory_version,
			replica_files.status AS replica_status,
			replica_files.version AS replica_version,
			inventory_files.created AS created,
			inventory_files.modified AS modified
		`).
		Joins("JOIN inventory_files ON inventory_files.id = replica_files.file_id").
		Where("replica_files.replica_id = ?", replicaID)
	if filter.Status != "" {
		query = query.Where("replica_files.status = ?", filter.Status)
	}
	err := query.
		Order("inventory_files.relative_uri asc").
		Scan(&files).Error
	if err != nil {
		return nil, err
	}
	values, err := replicaFileMetadataValues(r.db, replicaID, filter.Status)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].Metadata = values[files[i].FileID]
	}
	return files, nil
}

func (r *ReplicaRepository) Update(replica *model.Replica) error {
	return r.db.Save(replica).Error
}

func (r *ReplicaRepository) UpdateWithCommands(replica *model.Replica, commands ...*model.Command) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(replica).Error; err != nil {
			return err
		}
		for _, command := range commands {
			if command == nil {
				continue
			}
			command.NodeID = replica.NodeID
			if len(command.Payload) == 0 {
				command.Payload = []byte("{}")
			}
			if err := tx.Create(command).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *ReplicaRepository) UpdateFileStatus(replicaID, fileID uint, status model.ReplicaFileStatus, version *uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var replicaFile model.ReplicaFile
		if err := tx.Where("replica_id = ? AND file_id = ?", replicaID, fileID).First(&replicaFile).Error; err != nil {
			return err
		}

		if status == model.ReplicaFileStatusSynchronized {
			if version == nil {
				return ErrInvalidReplicaFileUpdate
			}
			var inventoryFile model.InventoryFile
			if err := tx.First(&inventoryFile, fileID).Error; err != nil {
				return err
			}
			if inventoryFile.Version != *version {
				return ErrReplicaFileVersionStale
			}
			replicaFile.Version = *version
		}

		replicaFile.Status = status
		return tx.Save(&replicaFile).Error
	})
}

func (r *ReplicaRepository) UpdateFileStatusValidatingSource(replicaID, fileID uint, status model.ReplicaFileStatus) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var replicaFile model.ReplicaFile
		if err := tx.Where("replica_id = ? AND file_id = ?", replicaID, fileID).First(&replicaFile).Error; err != nil {
			return err
		}

		validateSource := status == model.ReplicaFileStatusPending && replicaFile.Status == model.ReplicaFileStatusSynchronized
		replicaFile.Status = status
		if err := tx.Save(&replicaFile).Error; err != nil {
			return err
		}
		if !validateSource {
			return nil
		}

		var replica model.Replica
		if err := tx.First(&replica, replicaID).Error; err != nil {
			return err
		}
		if _, err := r.selectReconcileSource(tx, replica); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvalidReplicaFileUpdate
			}
			return err
		}
		return nil
	})
}

func (r *ReplicaRepository) ReportFileChanges(replicaID uint, updates []ReplicaFileUpdate, payloadBuilders ...ReconcilePayloadBuilder) ([]model.Command, error) {
	var commands []model.Command
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var replica model.Replica
		if err := tx.First(&replica, replicaID).Error; err != nil {
			return err
		}

		affectedReplicaIDs := make(map[uint]struct{})
		shareFilesAdded := false
		metadataFilled := false
		addShareFile := func(update ReplicaFileUpdate) error {
			if update.ShareID == nil {
				return nil
			}
			if err := addReportedShareFile(tx, replica, update); err != nil {
				return err
			}
			shareFilesAdded = true
			return nil
		}
		for _, update := range updates {
			if update.ShareID != nil {
				if err := validateReportedShare(tx, replica, *update.ShareID); err != nil {
					return err
				}
			}
			if update.Action == model.ReplicaFileActionDeleted {
				affected, err := r.handleDeletedReportedFile(tx, replica, update)
				if err != nil {
					return err
				}
				for _, replicaID := range affected {
					affectedReplicaIDs[replicaID] = struct{}{}
				}
				continue
			}

			handled, filled, err := r.handleNoContentReportedFile(tx, replica, update)
			if err != nil {
				return err
			}
			metadataFilled = metadataFilled || filled
			if handled {
				if err := addShareFile(update); err != nil {
					return err
				}
				continue
			}

			file, created, restored, err := r.resolveReportedInventoryFile(tx, replica.InventoryID, update)
			if err != nil {
				return err
			}
			if !created && !restored {
				authoritative, err := r.replicaFileIsAuthoritative(tx, replica.ID, file.ID, file.Version)
				if err != nil {
					return err
				}
				if !authoritative {
					if err := addShareFile(update); err != nil {
						return err
					}
					continue
				}
			}

			oldVersion := file.Version
			if created {
				file.Version = 1
			} else {
				file.Version++
			}
			file.Status = model.InventoryFileStatusActive
			file.Created = update.CreatedTime
			file.Modified = update.ModifiedTime
			file.Size = update.FileSize
			file.Hash = update.FileHash
			if err := tx.Save(file).Error; err != nil {
				return err
			}
			if err := replaceFileMetadata(tx, file.ID, file.Version, update.Metadata); err != nil {
				return err
			}

			action := model.FileJournalActionUpdated
			if created {
				action = model.FileJournalActionCreated
			} else if restored {
				action = model.FileJournalActionRestored
			}
			journal := model.FileJournal{
				FileID:      file.ID,
				InventoryID: file.InventoryID,
				ReplicaID:   replica.ID,
				Version:     oldVersion,
				Action:      action,
				Timestamp:   update.ModifiedTime,
			}
			if err := tx.Create(&journal).Error; err != nil {
				return err
			}

			var sourceReplicaFile model.ReplicaFile
			err = tx.Where("file_id = ? AND replica_id = ?", file.ID, replica.ID).First(&sourceReplicaFile).Error
			switch {
			case err == nil:
				sourceReplicaFile.Version = file.Version
				sourceReplicaFile.Status = model.ReplicaFileStatusSynchronized
				if err := tx.Save(&sourceReplicaFile).Error; err != nil {
					return err
				}
			case errors.Is(err, gorm.ErrRecordNotFound):
				sourceReplicaFile = model.ReplicaFile{
					FileID:    file.ID,
					ReplicaID: replica.ID,
					Version:   file.Version,
					Status:    model.ReplicaFileStatusSynchronized,
				}
				if err := tx.Create(&sourceReplicaFile).Error; err != nil {
					return err
				}
			default:
				return err
			}

			var destinationReplicas []model.Replica
			if err := tx.
				Where("inventory_id = ? AND id <> ? AND status = ?", replica.InventoryID, replica.ID, model.ReplicaStatusActive).
				Order("id asc").
				Find(&destinationReplicas).Error; err != nil {
				return err
			}
			for _, destinationReplica := range destinationReplicas {
				var destinationReplicaFile model.ReplicaFile
				err := tx.Where("file_id = ? AND replica_id = ?", file.ID, destinationReplica.ID).First(&destinationReplicaFile).Error
				switch {
				case err == nil:
					destinationReplicaFile.Status = model.ReplicaFileStatusPending
					if err := tx.Save(&destinationReplicaFile).Error; err != nil {
						return err
					}
				case errors.Is(err, gorm.ErrRecordNotFound):
					destinationReplicaFile = model.ReplicaFile{
						FileID:    file.ID,
						ReplicaID: destinationReplica.ID,
						Version:   0,
						Status:    model.ReplicaFileStatusPending,
					}
					if err := tx.Create(&destinationReplicaFile).Error; err != nil {
						return err
					}
				default:
					return err
				}
				affectedReplicaIDs[destinationReplica.ID] = struct{}{}
			}
			if err := addShareFile(update); err != nil {
				return err
			}
		}

		if shareFilesAdded {
			command := NewReplicaRefreshStateCommand(replica.NodeID, replica.ID)
			if err := createShareRefreshCommand(tx, command); err != nil {
				return err
			}
			commands = append(commands, *command)
		}

		if metadataFilled {
			// Metadata backfill bumps no version and creates no reconciliation, so nodes holding other replicas
			// reload the file list of their replica to see the new metadata.
			var others []model.Replica
			if err := tx.
				Where("inventory_id = ? AND id <> ? AND status = ?", replica.InventoryID, replica.ID, model.ReplicaStatusActive).
				Order("id").
				Find(&others).Error; err != nil {
				return err
			}
			for _, other := range others {
				command := NewReplicaRefreshStateCommand(other.NodeID, other.ID)
				if err := createShareRefreshCommand(tx, command); err != nil {
					return err
				}
				commands = append(commands, *command)
			}
		}

		if len(payloadBuilders) > 0 && len(affectedReplicaIDs) > 0 {
			destinationIDs := make([]uint, 0, len(affectedReplicaIDs))
			for replicaID := range affectedReplicaIDs {
				destinationIDs = append(destinationIDs, replicaID)
			}
			sort.Slice(destinationIDs, func(i, j int) bool {
				return destinationIDs[i] < destinationIDs[j]
			})

			for _, destinationID := range destinationIDs {
				var destination model.Replica
				if err := tx.First(&destination, destinationID).Error; err != nil {
					return err
				}
				command, err := r.createReconcileCommand(tx, destination, payloadBuilders[0], nil)
				if err != nil {
					return err
				}
				commands = append(commands, command)
			}
		}

		return nil
	})
	return commands, err
}

// validateReportedShare accepts only active subset shares of the reporting replica. Adding a file to a share without
// share files would turn a whole-replica share into a subset share.
func validateReportedShare(tx *gorm.DB, replica model.Replica, shareID uint) error {
	var share model.Share
	if err := tx.First(&share, shareID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidReplicaFileUpdate
		}
		return err
	}
	if share.ReplicaID != replica.ID || share.Status != model.ShareStatusActive {
		return ErrInvalidReplicaFileUpdate
	}
	var count int64
	if err := tx.Model(&model.ShareFile{}).Where("share_id = ?", shareID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrInvalidReplicaFileUpdate
	}
	return nil
}

// addReportedShareFile adds the authoritative file matching the reported content to the share.
func addReportedShareFile(tx *gorm.DB, replica model.Replica, update ReplicaFileUpdate) error {
	var file model.InventoryFile
	err := tx.Where("inventory_id = ? AND relative_uri = ? AND status = ?", replica.InventoryID, update.RelativeURI, model.InventoryFileStatusActive).
		First(&file).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrInvalidReplicaFileUpdate
	}
	if err != nil {
		return err
	}
	if !sameReportedFileContent(file, update) {
		return ErrInvalidReplicaFileUpdate
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&model.ShareFile{ShareID: *update.ShareID, FileID: file.ID}).Error
}

func (r *ReplicaRepository) ReportDownstreamFileChanges(replicaID uint, updates []ReplicaFileUpdate, payloadBuilder ReconcilePayloadBuilder) ([]model.Command, error) {
	var commands []model.Command
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var replica model.Replica
		if err := tx.First(&replica, replicaID).Error; err != nil {
			return err
		}
		if replica.UpstreamReplicaID == nil {
			return ErrInvalidReplicaFileUpdate
		}

		deleteSet := make(map[string]struct{})
		hasPendingRepair := false
		for _, update := range updates {
			var file model.InventoryFile
			var err error
			if update.FileID != nil {
				err = tx.First(&file, *update.FileID).Error
			} else {
				err = tx.
					Where("inventory_id = ? AND relative_uri = ?", replica.InventoryID, update.RelativeURI).
					First(&file).Error
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if update.FileID != nil {
					return err
				}
				deleteSet[update.RelativeURI] = struct{}{}
				continue
			}
			if err != nil {
				return err
			}
			if file.InventoryID != replica.InventoryID || file.RelativeURI != update.RelativeURI {
				return ErrInvalidReplicaFileUpdate
			}
			if file.Status != model.InventoryFileStatusActive {
				deleteSet[update.RelativeURI] = struct{}{}
				continue
			}
			if update.Action != model.ReplicaFileActionDeleted && sameReportedFileContent(file, update) {
				continue
			}

			var replicaFile model.ReplicaFile
			err = tx.Where("file_id = ? AND replica_id = ?", file.ID, replica.ID).First(&replicaFile).Error
			switch {
			case err == nil:
				if replicaFile.Status != model.ReplicaFileStatusPending {
					replicaFile.Status = model.ReplicaFileStatusPending
					if err := tx.Save(&replicaFile).Error; err != nil {
						return err
					}
				}
			case errors.Is(err, gorm.ErrRecordNotFound):
				replicaFile = model.ReplicaFile{
					FileID:    file.ID,
					ReplicaID: replica.ID,
					Version:   0,
					Status:    model.ReplicaFileStatusPending,
				}
				if err := tx.Create(&replicaFile).Error; err != nil {
					return err
				}
			default:
				return err
			}
			hasPendingRepair = true
		}

		deleteRelativeURIs := make([]string, 0, len(deleteSet))
		for relativeURI := range deleteSet {
			deleteRelativeURIs = append(deleteRelativeURIs, relativeURI)
		}
		sort.Strings(deleteRelativeURIs)
		if !hasPendingRepair && len(deleteRelativeURIs) == 0 {
			return nil
		}

		command, err := r.createReconcileCommand(tx, replica, payloadBuilder, deleteRelativeURIs)
		if err != nil {
			return err
		}
		commands = append(commands, command)
		return nil
	})
	return commands, err
}

func (r *ReplicaRepository) handleDeletedReportedFile(tx *gorm.DB, replica model.Replica, update ReplicaFileUpdate) ([]uint, error) {
	if update.FileID == nil {
		return nil, ErrInvalidReplicaFileUpdate
	}

	var file model.InventoryFile
	if err := tx.First(&file, *update.FileID).Error; err != nil {
		return nil, err
	}
	if file.InventoryID != replica.InventoryID || file.RelativeURI != update.RelativeURI {
		return nil, ErrInvalidReplicaFileUpdate
	}

	if file.Status == model.InventoryFileStatusDeleted {
		return nil, r.upsertSynchronizedReplicaFile(tx, replica.ID, file.ID, file.Version)
	}
	authoritative, err := r.replicaFileIsAuthoritative(tx, replica.ID, file.ID, file.Version)
	if err != nil {
		return nil, err
	}
	if !authoritative {
		return nil, nil
	}

	oldVersion := file.Version
	file.Version++
	file.Status = model.InventoryFileStatusDeleted
	if err := tx.Save(&file).Error; err != nil {
		return nil, err
	}

	journal := model.FileJournal{
		FileID:      file.ID,
		InventoryID: file.InventoryID,
		ReplicaID:   replica.ID,
		Version:     oldVersion,
		Action:      model.FileJournalActionDeleted,
		Timestamp:   time.Now().UTC(),
	}
	if err := tx.Create(&journal).Error; err != nil {
		return nil, err
	}

	if err := r.upsertSynchronizedReplicaFile(tx, replica.ID, file.ID, file.Version); err != nil {
		return nil, err
	}

	var destinationReplicas []model.Replica
	if err := tx.
		Where("inventory_id = ? AND id <> ? AND status = ?", replica.InventoryID, replica.ID, model.ReplicaStatusActive).
		Order("id asc").
		Find(&destinationReplicas).Error; err != nil {
		return nil, err
	}
	affectedReplicaIDs := make([]uint, 0, len(destinationReplicas))
	for _, destinationReplica := range destinationReplicas {
		var destinationReplicaFile model.ReplicaFile
		err := tx.Where("file_id = ? AND replica_id = ?", file.ID, destinationReplica.ID).First(&destinationReplicaFile).Error
		switch {
		case err == nil:
			destinationReplicaFile.Status = model.ReplicaFileStatusPending
			if err := tx.Save(&destinationReplicaFile).Error; err != nil {
				return nil, err
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			destinationReplicaFile = model.ReplicaFile{
				FileID:    file.ID,
				ReplicaID: destinationReplica.ID,
				Version:   0,
				Status:    model.ReplicaFileStatusPending,
			}
			if err := tx.Create(&destinationReplicaFile).Error; err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
		affectedReplicaIDs = append(affectedReplicaIDs, destinationReplica.ID)
	}

	return affectedReplicaIDs, nil
}

func (r *ReplicaRepository) handleNoContentReportedFile(tx *gorm.DB, replica model.Replica, update ReplicaFileUpdate) (bool, bool, error) {
	var file model.InventoryFile
	var err error
	filled := false
	if update.FileID != nil {
		err = tx.First(&file, *update.FileID).Error
	} else {
		err = tx.
			Where("inventory_id = ? AND relative_uri = ?", replica.InventoryID, update.RelativeURI).
			First(&file).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if file.InventoryID != replica.InventoryID || file.RelativeURI != update.RelativeURI {
		return false, false, nil
	}
	if file.Status != model.InventoryFileStatusActive || !sameReportedFileContent(file, update) {
		return false, false, nil
	}

	authoritative, err := r.replicaFileIsAuthoritative(tx, replica.ID, file.ID, file.Version)
	if err != nil {
		return false, false, err
	}
	if authoritative && replica.UpstreamReplicaID == nil {
		filled, err = fillMissingFileMetadata(tx, file.ID, file.Version, update.Metadata)
		if err != nil {
			return false, false, err
		}
	}

	var replicaFile model.ReplicaFile
	err = tx.Where("file_id = ? AND replica_id = ?", file.ID, replica.ID).First(&replicaFile).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, filled, r.upsertSynchronizedReplicaFile(tx, replica.ID, file.ID, file.Version)
	}
	if err != nil {
		return false, false, err
	}
	replicaFile.Version = file.Version
	replicaFile.Status = model.ReplicaFileStatusSynchronized
	return true, filled, tx.Save(&replicaFile).Error
}

func (r *ReplicaRepository) upsertSynchronizedReplicaFile(tx *gorm.DB, replicaID, fileID, version uint) error {
	var replicaFile model.ReplicaFile
	err := tx.Where("file_id = ? AND replica_id = ?", fileID, replicaID).First(&replicaFile).Error
	switch {
	case err == nil:
		replicaFile.Version = version
		replicaFile.Status = model.ReplicaFileStatusSynchronized
		return tx.Save(&replicaFile).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		replicaFile = model.ReplicaFile{
			FileID:    fileID,
			ReplicaID: replicaID,
			Version:   version,
			Status:    model.ReplicaFileStatusSynchronized,
		}
		return tx.Create(&replicaFile).Error
	default:
		return err
	}
}

func (r *ReplicaRepository) replicaFileIsAuthoritative(tx *gorm.DB, replicaID, fileID, inventoryVersion uint) (bool, error) {
	var replicaFile model.ReplicaFile
	err := tx.Where("file_id = ? AND replica_id = ?", fileID, replicaID).First(&replicaFile).Error
	switch {
	case err == nil:
		return replicaFile.Status == model.ReplicaFileStatusSynchronized && replicaFile.Version == inventoryVersion, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return false, nil
	default:
		return false, err
	}
}

func sameReportedFileContent(file model.InventoryFile, update ReplicaFileUpdate) bool {
	return file.RelativeURI == update.RelativeURI &&
		file.Size == update.FileSize &&
		file.Hash == update.FileHash
}

func (r *ReplicaRepository) resolveReportedInventoryFile(tx *gorm.DB, inventoryID uint, update ReplicaFileUpdate) (*model.InventoryFile, bool, bool, error) {
	if update.FileID != nil {
		var file model.InventoryFile
		if err := tx.First(&file, *update.FileID).Error; err != nil {
			return nil, false, false, err
		}
		if file.InventoryID != inventoryID || file.RelativeURI != update.RelativeURI {
			return nil, false, false, ErrInvalidReplicaFileUpdate
		}
		return &file, false, file.Status == model.InventoryFileStatusDeleted, nil
	}

	var existing model.InventoryFile
	err := tx.
		Where("inventory_id = ? AND relative_uri = ?", inventoryID, update.RelativeURI).
		First(&existing).Error
	switch {
	case err == nil:
		if existing.Status == model.InventoryFileStatusDeleted {
			return &existing, false, true, nil
		}
		return nil, false, false, ErrInvalidReplicaFileUpdate
	case errors.Is(err, gorm.ErrRecordNotFound):
		return &model.InventoryFile{
			InventoryID: inventoryID,
			RelativeURI: update.RelativeURI,
			Status:      model.InventoryFileStatusActive,
		}, true, false, nil
	default:
		return nil, false, false, err
	}
}

func (r *ReplicaRepository) CreateCommand(command *model.Command) error {
	return r.db.Create(command).Error
}
