package model

import (
	"encoding/json"
	"time"
)

type Inventory struct {
	ID       uint            `gorm:"primaryKey" json:"id"`
	Name     string          `gorm:"size:255" json:"name"`
	Status   InventoryStatus `gorm:"size:32;not null" json:"status"`
	Type     InventoryType   `gorm:"size:32;not null" json:"type"`
	Replicas []Replica       `gorm:"foreignKey:InventoryID" json:"replicas,omitempty"`
}

func (Inventory) TableName() string {
	return "inventories"
}

type InventoryFile struct {
	ID          uint                `gorm:"primaryKey" json:"id"`
	InventoryID uint                `gorm:"index;not null" json:"inventory_id"`
	RelativeURI string              `gorm:"size:2048;not null" json:"relative_uri"`
	Status      InventoryFileStatus `gorm:"size:32;not null" json:"status"`
	Size        int64               `json:"size"`
	Hash        string              `gorm:"size:255" json:"hash"`
	Version     uint                `gorm:"not null;default:0" json:"version"`
	Created     time.Time           `json:"created"`
	Modified    time.Time           `json:"modified"`
	Inventory   Inventory           `gorm:"constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

func (InventoryFile) TableName() string {
	return "inventory_files"
}

// FileMetadata is file-type specific viewer metadata (capture time, dimensions, duration...) of an inventory file.
// It is extracted from the file version it references and never participates in replication.
type FileMetadata struct {
	FileID        uint          `gorm:"primaryKey;autoIncrement:false;column:file_id" json:"file_id"`
	FileVersion   uint          `gorm:"not null" json:"file_version"`
	ExtractedTime time.Time     `gorm:"not null" json:"extracted_time"`
	Source        string        `gorm:"primaryKey;size:32" json:"source"`
	Key           string        `gorm:"primaryKey;size:64" json:"key"`
	ValueType     string        `gorm:"size:16;not null" json:"value_type"`
	Value         string        `gorm:"size:1024;not null" json:"value"`
	File          InventoryFile `gorm:"foreignKey:FileID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (FileMetadata) TableName() string {
	return "file_metadata"
}

type FileJournal struct {
	ID          uint              `gorm:"primaryKey" json:"id"`
	FileID      uint              `gorm:"index;not null" json:"file_id"`
	InventoryID uint              `gorm:"index;not null" json:"inventory_id"`
	ReplicaID   uint              `gorm:"index;not null" json:"replica_id"`
	Version     uint              `gorm:"not null" json:"version"`
	Action      FileJournalAction `gorm:"size:32;not null" json:"action"`
	Timestamp   time.Time         `gorm:"not null" json:"timestamp"`
}

func (FileJournal) TableName() string {
	return "file_journal"
}

type Node struct {
	ID        string     `gorm:"primaryKey;size:255" json:"id"`
	Status    NodeStatus `gorm:"size:32;not null" json:"status"`
	Secret    string     `gorm:"size:255;not null" json:"-"`
	Address   string     `gorm:"size:2048" json:"address"`
	Sharing   bool       `gorm:"not null;default:false;" json:"sharing_enabled"`
	PublicKey string     `gorm:"type:text" json:"public_key,omitempty"`
	Interval  *float64   `json:"interval"`
	LastSeen  *time.Time `json:"last_seen"`
	Version   *string    `gorm:"type:text" json:"version,omitempty"`
	Commit    *string    `gorm:"type:text" json:"commit,omitempty"`
	Build     *string    `gorm:"type:text" json:"build,omitempty"`
	Token     *NodeToken `gorm:"foreignKey:NodeID;references:ID" json:"token,omitempty"`
	Commands  []Command  `gorm:"foreignKey:NodeID;references:ID" json:"commands,omitempty"`
	Replicas  []Replica  `gorm:"foreignKey:NodeID;references:ID" json:"replicas,omitempty"`
}

func (Node) TableName() string {
	return "nodes"
}

type NodeToken struct {
	NodeID            string     `gorm:"primaryKey;size:255" json:"node_id"`
	RefreshHash       string     `gorm:"column:refresh_hash;size:255;not null;uniqueIndex" json:"-"`
	RefreshExpiration time.Time  `gorm:"column:refresh_expiration;not null;index" json:"refresh_expiration"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	Node              Node       `gorm:"foreignKey:NodeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (NodeToken) TableName() string {
	return "node_tokens"
}

type Setting struct {
	Key   string `gorm:"primaryKey;size:255" json:"key"`
	Value string `gorm:"type:text;not null" json:"value"`
}

func (Setting) TableName() string {
	return "settings"
}

type Command struct {
	ID        uint            `gorm:"primaryKey" json:"id"`
	NodeID    string          `gorm:"size:255;index;not null" json:"node_id"`
	Type      CommandType     `gorm:"size:64;not null" json:"type"`
	Status    CommandStatus   `gorm:"size:32;not null;index" json:"status"`
	Payload   json.RawMessage `gorm:"type:json" json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	LastError *string         `gorm:"size:2048" json:"last_error,omitempty"`
	Node      Node            `gorm:"foreignKey:NodeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (Command) TableName() string {
	return "commands"
}

type Replica struct {
	ID                uint          `gorm:"primaryKey" json:"id"`
	InventoryID       uint          `gorm:"index;not null" json:"inventory_id"`
	NodeID            string        `gorm:"size:255;index;not null" json:"node_id"`
	URI               string        `gorm:"size:2048;not null" json:"uri"`
	Status            ReplicaStatus `gorm:"size:32;not null" json:"status"`
	Type              ReplicaType   `gorm:"size:32;not null" json:"type"`
	UpstreamReplicaID *uint         `gorm:"index" json:"upstream_replica_id,omitempty"`
	StorageProfile    string        `gorm:"size:255" json:"storage_profile,omitempty"`
	FollowSymlinks    bool          `gorm:"not null;default:false" json:"follow_symlinks"`
	Inventory         Inventory     `gorm:"foreignKey:InventoryID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	Node              Node          `gorm:"foreignKey:NodeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	UpstreamReplica   *Replica      `gorm:"foreignKey:UpstreamReplicaID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL;" json:"-"`
}

func (Replica) TableName() string {
	return "replicas"
}

type ReplicaFile struct {
	FileID    uint              `gorm:"primaryKey;autoIncrement:false;column:file_id" json:"file_id"`
	ReplicaID uint              `gorm:"primaryKey;autoIncrement:false;column:replica_id" json:"replica_id"`
	Version   uint              `gorm:"not null;default:0" json:"version"`
	Status    ReplicaFileStatus `gorm:"size:32;not null" json:"status"`
	File      InventoryFile     `gorm:"foreignKey:FileID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Replica   Replica           `gorm:"foreignKey:ReplicaID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (ReplicaFile) TableName() string {
	return "replica_files"
}

type Share struct {
	ID              uint            `gorm:"primaryKey" json:"id"`
	ReplicaID       uint            `gorm:"index;not null" json:"replica_id"`
	Name            string          `gorm:"size:255" json:"name"`
	Status          ShareStatus     `gorm:"size:32;not null" json:"status"`
	LinkHash        *string         `gorm:"size:255" json:"link_hash"`
	ShareExpiration *time.Time      `json:"share_expiration"`
	Properties      ShareProperties `gorm:"type:json;serializer:json" json:"properties"`
	Replica         Replica         `gorm:"foreignKey:ReplicaID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

type ShareProperties struct {
	View          *string `json:"view"`
	PageSize      *int    `json:"page_size"`
	ThumbnailSize *int    `json:"thumbnail_size"`
	Theme         *string `json:"theme"`
	Sort          *string `json:"sort"`
	Order         *string `json:"order"`
	FuseEnabled   *bool   `json:"fuse_enabled"`
}

func (Share) TableName() string {
	return "shares"
}

type ShareFile struct {
	ShareID uint          `gorm:"primaryKey;autoIncrement:false;column:share_id" json:"share_id"`
	FileID  uint          `gorm:"primaryKey;autoIncrement:false;column:file_id;index" json:"file_id"`
	Share   Share         `gorm:"foreignKey:ShareID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	File    InventoryFile `gorm:"foreignKey:FileID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (ShareFile) TableName() string {
	return "share_files"
}

type User struct {
	ID       uint        `gorm:"primaryKey" json:"id"`
	Username string      `gorm:"size:255;uniqueIndex;not null" json:"username"`
	Name     string      `gorm:"size:255" json:"name"`
	Status   UserStatus  `gorm:"size:32;not null" json:"status"`
	Password string      `gorm:"size:255;not null" json:"-"`
	Tokens   []UserToken `json:"tokens,omitempty"`
	Roles    []Role      `gorm:"many2many:user_role;" json:"roles,omitempty"`
}

func (User) TableName() string {
	return "users"
}

type UserToken struct {
	ID                uint      `gorm:"primaryKey" json:"id"`
	UserID            uint      `gorm:"not null;index" json:"user_id"`
	RefreshHash       string    `gorm:"column:refresh_hash;size:255;not null;uniqueIndex" json:"-"`
	RefreshExpiration time.Time `gorm:"column:refresh_expiration;not null;index" json:"refresh_expiration"`
	User              User      `gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (UserToken) TableName() string {
	return "user_tokens"
}

type UserRole struct {
	UserID uint `gorm:"primaryKey;column:user_id" json:"user_id"`
	RoleID uint `gorm:"primaryKey;column:role_id" json:"role_id"`
}

func (UserRole) TableName() string {
	return "user_role"
}

type Role struct {
	ID          uint         `gorm:"primaryKey" json:"id"`
	Name        string       `gorm:"size:255;uniqueIndex;not null" json:"name"`
	Description string       `gorm:"size:1024" json:"description"`
	Status      RoleStatus   `gorm:"size:32;not null" json:"status"`
	Permissions []Permission `gorm:"foreignKey:RoleID" json:"permissions,omitempty"`
}

func (Role) TableName() string {
	return "roles"
}

type Permission struct {
	ID       uint               `gorm:"primaryKey" json:"id"`
	RoleID   uint               `gorm:"not null;index" json:"role_id"`
	Resource PermissionResource `gorm:"size:64;not null" json:"resource"`
	Action   PermissionAction   `gorm:"column:actions;size:64;not null" json:"actions"`
	Role     Role               `gorm:"foreignKey:RoleID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (Permission) TableName() string {
	return "permissions"
}

type ShareUser struct {
	ID        uint  `gorm:"primaryKey" json:"id"`
	UserID    *uint `gorm:"index" json:"user_id"`
	ShareID   uint  `gorm:"index;not null" json:"share_id"`
	Anonymous bool  `gorm:"not null;default:false;check:share_users_user_anonymous_check,(anonymous = false AND user_id IS NOT NULL) OR (anonymous = true AND user_id IS NULL)" json:"anonymous"`
	User      User  `gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Share     Share `gorm:"foreignKey:ShareID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (ShareUser) TableName() string {
	return "share_users"
}

type InventoryUser struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	UserID      uint      `gorm:"index;not null" json:"user_id"`
	InventoryID uint      `gorm:"index;not null" json:"inventory_id"`
	User        User      `gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Inventory   Inventory `gorm:"foreignKey:InventoryID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

func (InventoryUser) TableName() string {
	return "inventory_users"
}

type SharePermission struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	ShareUserID uint      `gorm:"index;not null" json:"share_user_id"`
	Permission  string    `gorm:"size:64;not null" json:"permission"`
	ShareUser   ShareUser `gorm:"foreignKey:ShareUserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (SharePermission) TableName() string {
	return "share_permissions"
}

type InventoryPermission struct {
	ID              uint          `gorm:"primaryKey" json:"id"`
	InventoryUserID uint          `gorm:"index;not null" json:"inventory_user_id"`
	Permission      string        `gorm:"size:64;not null" json:"permission"`
	InventoryUser   InventoryUser `gorm:"foreignKey:InventoryUserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
}

func (InventoryPermission) TableName() string {
	return "inventory_permissions"
}

// UserLog is an audit entry for authentication and user management actions.
// It has no foreign keys so entries outlive the users, roles and nodes they reference.
type UserLog struct {
	ID            uint          `gorm:"primaryKey" json:"id"`
	Timestamp     time.Time     `gorm:"not null;index" json:"timestamp"`
	Action        UserLogAction `gorm:"size:32;not null;index" json:"action"`
	Success       bool          `gorm:"not null" json:"success"`
	Message       *string       `gorm:"size:2048" json:"message,omitempty"`
	UserID        *uint         `gorm:"index" json:"user_id,omitempty"`
	RoleID        *uint         `gorm:"index" json:"role_id,omitempty"`
	ActionUserID  *uint         `gorm:"index" json:"action_user_id,omitempty"`
	SourceAddress *string       `gorm:"size:255" json:"source_address,omitempty"`
	NodeID        string        `gorm:"size:255;not null" json:"node_id"`
}

func (UserLog) TableName() string {
	return "user_logs"
}

// ShareLog is an append-only audit record of changes to shares and share permissions.
// It has no foreign keys so rows outlive the shares and users they refer to.
type ShareLog struct {
	ID            uint           `gorm:"primaryKey" json:"id"`
	Timestamp     time.Time      `gorm:"not null;index" json:"timestamp"`
	Action        ShareLogAction `gorm:"size:32;not null;index" json:"action"`
	Success       bool           `gorm:"not null" json:"success"`
	Message       *string        `gorm:"size:2048" json:"message,omitempty"`
	ShareID       *uint          `gorm:"index" json:"share_id,omitempty"`
	UserID        *uint          `gorm:"index" json:"user_id,omitempty"`
	Anonymous     bool           `gorm:"not null;default:false" json:"anonymous"`
	ActionUserID  *uint          `gorm:"index" json:"action_user_id,omitempty"`
	SourceAddress *string        `gorm:"size:255" json:"source_address,omitempty"`
	NodeID        string         `gorm:"size:255;not null" json:"node_id"`
}

func (ShareLog) TableName() string {
	return "share_logs"
}

// ShareAccessLog is an append-only record of access to shares, created on storage nodes and
// uploaded to the coordinator in batches. The id is assigned by the originating node and is
// unique per node, so the primary key is (node_id, id).
type ShareAccessLog struct {
	ID            uint64               `gorm:"primaryKey;autoIncrement:false" json:"id"`
	NodeID        string               `gorm:"primaryKey;size:255" json:"node_id"`
	Timestamp     time.Time            `gorm:"not null;index;index:idx_share_access_logs_share_time,priority:2" json:"timestamp"`
	Action        ShareAccessLogAction `gorm:"size:32;not null;index" json:"action"`
	Success       bool                 `gorm:"not null" json:"success"`
	Message       *string              `gorm:"size:2048" json:"message,omitempty"`
	ShareID       *uint                `gorm:"index:idx_share_access_logs_share_time,priority:1" json:"share_id,omitempty"`
	FileID        *uint                `gorm:"index" json:"file_id,omitempty"`
	Path          *string              `gorm:"size:1024" json:"path,omitempty"`
	UserID        *uint                `gorm:"index" json:"user_id,omitempty"`
	Anonymous     bool                 `gorm:"not null" json:"anonymous"`
	Source        ShareAccessLogSource `gorm:"size:16;not null" json:"source"`
	Bytes         *int64               `json:"bytes,omitempty"`
	SourceAddress *string              `gorm:"size:255" json:"source_address,omitempty"`
	ReceivedAt    time.Time            `gorm:"not null" json:"received_at"`
}

func (ShareAccessLog) TableName() string {
	return "share_access_logs"
}

// NodeLogCursor is the highest node log id the coordinator has processed for a node,
// across all node log types.
type NodeLogCursor struct {
	NodeID    string    `gorm:"primaryKey;size:255" json:"node_id"`
	LastID    uint64    `gorm:"not null" json:"last_id"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}

func (NodeLogCursor) TableName() string {
	return "node_log_cursors"
}

// InventoryLog records a successful inventory change made through the Coordinator Admin API.
type InventoryLog struct {
	ID            uint               `gorm:"primaryKey" json:"id"`
	Timestamp     time.Time          `gorm:"not null;index" json:"timestamp"`
	Action        InventoryLogAction `gorm:"size:32;not null;index" json:"action"`
	Message       *string            `gorm:"size:2048" json:"message,omitempty"`
	InventoryID   uint               `gorm:"not null;index" json:"inventory_id"`
	UserID        *uint              `gorm:"index" json:"user_id,omitempty"`
	ActionUserID  *uint              `gorm:"index" json:"action_user_id,omitempty"`
	SourceAddress *string            `gorm:"size:255" json:"source_address,omitempty"`
	Inventory     Inventory          `gorm:"foreignKey:InventoryID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	User          *User              `gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	ActionUser    *User              `gorm:"foreignKey:ActionUserID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

func (InventoryLog) TableName() string {
	return "inventory_logs"
}

// ReplicaLog records a successful replica change made through the Coordinator Admin API.
type ReplicaLog struct {
	ID            uint             `gorm:"primaryKey" json:"id"`
	Timestamp     time.Time        `gorm:"not null;index" json:"timestamp"`
	Action        ReplicaLogAction `gorm:"size:32;not null;index" json:"action"`
	Message       *string          `gorm:"size:2048" json:"message,omitempty"`
	ReplicaID     uint             `gorm:"not null;index" json:"replica_id"`
	InventoryID   uint             `gorm:"not null;index" json:"inventory_id"`
	ReplicaNodeID string           `gorm:"size:255;not null;index" json:"replica_node_id"`
	ActionUserID  *uint            `gorm:"index" json:"action_user_id,omitempty"`
	SourceAddress *string          `gorm:"size:255" json:"source_address,omitempty"`
	Replica       Replica          `gorm:"foreignKey:ReplicaID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	Inventory     Inventory        `gorm:"foreignKey:InventoryID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	ReplicaNode   Node             `gorm:"foreignKey:ReplicaNodeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	ActionUser    *User            `gorm:"foreignKey:ActionUserID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

func (ReplicaLog) TableName() string {
	return "replica_logs"
}

// NodeLog records a successful node change made through the Coordinator Admin API.
type NodeLog struct {
	ID            uint          `gorm:"primaryKey" json:"id"`
	Timestamp     time.Time     `gorm:"not null;index" json:"timestamp"`
	Action        NodeLogAction `gorm:"size:32;not null;index" json:"action"`
	Message       *string       `gorm:"size:2048" json:"message,omitempty"`
	NodeID        string        `gorm:"size:255;not null;index" json:"node_id"`
	ActionUserID  *uint         `gorm:"index" json:"action_user_id,omitempty"`
	SourceAddress *string       `gorm:"size:255" json:"source_address,omitempty"`
	Node          Node          `gorm:"foreignKey:NodeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
	ActionUser    *User         `gorm:"foreignKey:ActionUserID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT;" json:"-"`
}

func (NodeLog) TableName() string {
	return "node_logs"
}

func AllModels() []any {
	return []any{
		&Inventory{},
		&InventoryFile{},
		&FileMetadata{},
		&FileJournal{},
		&Node{},
		&NodeToken{},
		&Setting{},
		&Command{},
		&Replica{},
		&ReplicaFile{},
		&Share{},
		&ShareFile{},
		&User{},
		&UserRole{},
		&Role{},
		&Permission{},
		&ShareUser{},
		&InventoryUser{},
		&SharePermission{},
		&InventoryPermission{},
		&UserToken{},
		&UserLog{},
		&ShareLog{},
		&ShareAccessLog{},
		&NodeLogCursor{},
		&InventoryLog{},
		&ReplicaLog{},
		&NodeLog{},
	}
}
