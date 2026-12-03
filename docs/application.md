# Replica service

A distributed, self-hosted file sharing and file replication service.  
While the initial idea for the service is to facilitate storage, backup and sharing of my own photo collection, 
it is not limited to specific data type: storage and replication functionality should be agnostic to data type and 
frontend is intended to be extensible to present different file types (images, audio, video, documents ...)

These are the main functionalities that the service offers:

* File sharing through the web interface  
* File replication trough rules

## Key concepts

### Inventory
Inventory entry is either a selected set of files or a folder holding a collection of files and folders (i.e. photos).

Inventory can have replication rules, sharing rules, ownership and permissions.  

Inventory can be created either for replication and/or for sharing but neither is mandatory on an inventory.

Inventories do not overlap: a file belongs to one inventory. The coordinator rejects a replica whose location equals,
contains or is inside the location of another active replica; filesystem locations are compared per node, S3 and SFTP
locations across all nodes. To share only part of an inventory, possibly with different permissions per subset, use
shares with selected files (see [Share](#share)).

### Replica
Each inventory has at least one replica which points to the physical location of data.  

Replica can be defined on local computer storage, cloud storage (i.e. aws s3, with ability to add support for more 
storage types) and removable storage, like external disk occasionally plugged into the computer to receive data backup.

An inventory can have multiple replicas with the following replication rules:
* Base replicas have `upstream_replica_id = null` and participate in multi-directional replication with other base 
  replicas of the same inventory.
* Downstream replicas have `upstream_replica_id` set to another replica in the same inventory and receive changes 
  from that upstream replica.
* Local changes reported from downstream replicas are not authoritative inventory changes. Known inventory files are
  marked pending and restored from the upstream replica without changing inventory versions or file journal entries.
  Unknown local files are deleted from the downstream replica.
* One-way replication replicas can form a tree structure where any downstream replica can have only one source.

### Share
It's a replica, or a selected subset of its files, accessible through the API and web interface with special
permissions allowing authenticated or anonymous users to read or update files based on per-share permissions.  

Share API and web interface are exposed on the same node on which replica exists.  

A replica can have multiple shares. A share without share files exposes the whole replica; a share with share files
(a subset share) exposes only those files. Share files are set as a list of file IDs when a share is created or
updated. Share files reference inventory files by ID:
* editing a file keeps it in the share
* deleting and restoring a file at the same path keeps it in the share
* renaming or moving a file removes it from the share, because it becomes a new inventory file
* deleting a file through a subset share keeps its share file entry, so a share user can't empty the share and expose
  the whole replica; only an administrator setting an empty file list makes it a whole-replica share again

An upload to a writable subset share is reported to the coordinator immediately with the share ID, and the coordinator
adds the new file to the share. Uploads are refused while the coordinator is unavailable, and an upload the
coordinator doesn't accept is removed from the replica.  

In case of conflicting permissions and rules (i.e. writeable share for read-only replica) it's up to the API to
detect conflicting settings and display an error.

#### Share user auth

Authenticated sharing uses normal coordinator-issued user access tokens. Storage nodes do not receive
`AUTH_JWT_SECRET`, do not validate normal user JWTs locally and do not mint user tokens. A storage node validates an
unseen user access token by calling the coordinator node-control user-token introspection endpoint with its node
access token, then caches only the positive result in memory until the earlier of the token expiration or the
configured sharing token cache duration.

The storage-node sharing API exposes `/api/share/auth/login`, `/api/share/auth/refresh` and `/api/share/auth/me` so a
sharing UI can authenticate through the storage node. In storage-only mode, login, refresh and logout are relayed to
the coordinator Node Control API `/node/users/auth/*` endpoints with the node access token and the client address, and
`me` is resolved through coordinator node-control token introspection (`/node/users/auth/validate`). The node never
relays user auth anonymously, so the coordinator can attribute the action to the storage node and its client. In coordinator +
storage mode, the same endpoints use the local coordinator auth service directly.

Anonymous sharing uses the share `link_hash` as the public non-guessable identifier. Anonymous access is available
only when the share has a `link_hash`, the share and replica are active, the share is not expired, and anonymous
permissions include `read`.

#### Share FUSE mount

A storage node can expose individual shares as read-only FUSE mounts. FUSE exposure is enabled per share through the
`fuse_enabled` share property and requires sharing to be enabled for the node. Each such active share assigned to the
node is mounted at `<sharing.fuse.path_prefix>/<sanitized-share-name>`; nodes without `sharing.fuse.path_prefix`
create no mounts. Mounts are derived from the same runtime state the sharing API uses and are created, updated and
removed on startup hydration, `refresh_state` and `refresh_config` commands; they add no authoritative state.
FUSE mounts are supported on Linux storage nodes, except 32-bit ARM (`linux-armv7`). Storage nodes on other platforms do not create mounts and do
not use `fuse_enabled` or `sharing.fuse.*`; a coordinator on any platform still manages `fuse_enabled` for Linux nodes.

On SIGINT or SIGTERM, the process cancels storage work and waits for FUSE unmount cleanup before exiting.
Cleanup retries failed unmounts and falls back to a lazy unmount on the final attempt, so busy mounts are detached;
failures remain tracked and are reported rather than treated as successful removal.
HTTP shutdown and the final wait for FUSE cleanup each have a ten-second limit. Forced termination can still leave
mounts behind.

On startup, the node locks `.replica-fuse.lock` under the configured prefix for exclusive mount management. This
file contains no authoritative state and is not removed on shutdown. Before mounting shares, it inspects the kernel
mount table and attempts to unmount disconnected `replica-share` FUSE mounts owned by the current OS user directly
under that prefix, including mounts for renamed or deleted shares. A disconnected mount is identified by
`ENOTCONN` when inspecting its root. Live, foreign, stacked or otherwise ambiguous mounts are left untouched and
block reuse of their paths. Confirmed disconnected mounts are removed with a lazy unmount, so they are cleared even
while still busy. Mount failures get at most one recovery-and-retry attempt, and only when a confirmed
disconnected Replica mount exists. When a share's mount is removed during reconciliation, a failed unmount falls back
to a lazy unmount; mounts that still fail are retried on subsequent reconciliation, and a replacement is not mounted
over them. Lazy unmounts use `fusermount3` or `fusermount`.

The FUSE view is read-only and has no per-share Replica permissions. Access is governed by OS mount permissions:
by default only the OS user running the storage node can access a mount, and `sharing.fuse.allow_other` widens
this. Files are reported as mode `0444` and synthetic directories as `0555`. Directory structure is derived from
file `relative_uri` segments, and file content is served through the same storage readers as the sharing API, using
ranged reads for S3-backed files. See [FUSE configuration](config.md#fuse-path-prefix).

### Users, ownership and permissions
Users can be authenticated or anonymous. Inventory and share can have one or more users and each user can have a list 
of actions allowed to perform for an inventory or share.

Replicas do not have explicit user's permissions - what can be done to an replica depends on an inventory permissions 
and replica type

### Design principles
- Coordinator database is the source of truth.
- Storage services never persist authoritative state.
- Node communication is coordinator-centric.
- Nodes initiate all coordinator communication.
- Replication is orchestrated by coordinator.
- Data integrity has priority over availability.

## Deployment model
Even though this is a distributed service that works with the distributed data, the main design goal is data integrity 
over availability, so it requires a designated coordinator node that holds the system state.  
All other nodes need the coordinator to be online and available for service to work.

## System components
![System components](system_components.jpg)

### Coordinator service + database + API + admin UI
There is only one coordinator service main database holding system state and exposing 
[Coordinator Admin API](api.md#coordinator-admin-api) for administration and
[Coordinator Node Control API](api.md#coordinator-node-control-api) for node coordination.

### Storage service + file transfer API
Part of the system that handles replica(s) on the filesystem or cloud storage. 
Each replica is handled by one storage service. Even in the case of cloud storage like s3, there is one storage service 
responsible for the replica. One storage service instance can manage multiple replicas on multiple locations.  
Storage service must have sufficient permissions and credentials to manage its replicas and must return appropriate 
error in case of permissions and/or credential problems.  
To avoid a split state scenario, the storage service will have no persisted state: it will authenticate with the 
coordinator, and then retrieve the state from the coordinator.
IT will periodically scan replicas and report changes to the coordinator, and ask for instructions on how to proceed. 
In case of the unavailable coordinator, it should halt all replication until the coordinator becomes available again.  
Storage service also exposes file transfer API for direct node-to-node file replication.  
Every storage service that exposes the file transfer API also exposes the storage-node sharing API. Whether the
sharing API has data to serve depends on currently assigned active shares and can change when runtime state is
refreshed from the coordinator.
  
### Sharing service + sharing UI
Sharing service is both a web app with UI with data presentation (previews for images, links for documents etc) and 
interface for data upload / replace / delete if share permissions allow it.  
Thumbnail generation is scheduled across the whole storage process. Cache hits bypass generation. On a
cache miss, the node limits concurrent source reads using its available CPU count and reserves estimated
memory before decoding an image or starting FFmpeg. JPEG and PNG originals stream through the decoder.
Image estimates use the original dimensions and resizing workspace. GIF processing also bounds the
memory used by animation frames. Local video jobs use a separate estimate within the same budget.

The node reserves up to one third of detected memory for thumbnail work and leaves additional headroom
when available memory falls. Linux uses host memory and finite cgroup v2 limits, including ancestor
limits. Windows uses available physical memory. Other platforms use a conservative fixed budget.
A file exceeding generation limits receives a generic SVG. Requests waiting on other generations may
be canceled. Sustained low memory with no generation left to finish returns HTTP 503 so clients can retry.
Scheduling requires no worker-count or memory settings.

The share grid and list request thumbnails as rows approach the viewport, including after pagination
or a view change. Replica logs thumbnail failures with the file ID and a category such as
`request_canceled`, `source_read`, `image_decode`, `cache_io`, or `memory_pressure`.

The share gallery image viewer displays the gallery thumbnail beneath the loading preview. The preview remains
visible while downloading so progressive images can refine as data arrives; the thumbnail is removed when the
preview finishes loading.
The sharing service uses the coordinator to resolve which replica to use and can even use local read-only replica for 
fast read and remote updateable replica for update.

## Database

![Database](database.jpg)

### Tables and fields descriptions

#### nodes
status - online, unreachable, offline, disabled, revoked  
secret - hashed secret for node to coordinator authentication   
address - node address reported to the coordinator  
sharing - flag to enable sharing API and UI on the node  
public_key - storage node public key reported to the coordinator  
interval - heartbeat interval reported by the node, in seconds  
last_seen - last time the node reported to the coordinator  

#### inventories
name - if not specified, will use folder or file name  
status - active, deleted  
type - file, folder  

#### inventory_files
relative_uri - file uri from the replica root. replica uri + relative_uri make full file path  
version - file version used for synchronization between replicas, if inventory version is above replica versions file in the replica needs to be synchronized  
status - active, deleted  

#### file_metadata
File-type specific viewer metadata of an inventory file, stored as key/value rows. See [File metadata](#file-metadata).  
file_id - inventory file the metadata belongs to; rows are deleted with the file  
file_version - inventory file version the values were extracted from  
extracted_time - time the coordinator stored the values  
source - extractor that produced the value: exif, image, mp4, mp3, flac, tags  
key - canonical metadata key, for example capture_time, width, duration_ms  
value_type - text, int, float, time, bool; each key always has the same value type  
value - value as a string in the canonical format of its value type  
Primary key is (file_id, source, key).

#### file_journal
action - crud action: created, updated, modified, deleted, restored  
replica_id - replica from which file changing action originates  
version - version on which action has been performed (old version)  
timestamp - action timestamp  

#### replicas
node_id - id of the service node on which replica exists  
uri - data prefix uri for the replica; full file paths are formed from replica `uri` plus `inventory_files.relative_uri`
status - active, deleted  
type - storage, filesystem, removable
upstream_replica_id - nullable reference to another replica in the same inventory; null means base multi-directional replica, non-null means downstream/read-only from replication perspective
follow_symlinks - whether the storage node follows file symbolic links for filesystem or SFTP storage replicas; defaults to false

#### replica_files
version - last file version in the replica  
status - changed, pending, synchronized, conflict, error:  
 - changed - local change that needs to be propagated in the case of multi-directional replication or overridden 
   in case of read-only replication  
 - pending - waiting for remote changes to be applied to the local copy  
 - synchronized - all changes reconciled, nothing to do  
 - conflict - multiple changes detected, requires manual fix  
 - error - problems other than conflict, for example permission problem

#### shares
name - if not specified, will use inventory name  
status - active, deleted  
link_hash - optional link hash  
share_expiration - optional share expiration  
properties - JSON object containing optional share UI defaults (`view`, `page_size`, `thumbnail_size`, `theme`, `sort`,
`order`) and the optional `fuse_enabled` flag for exposing the share as a read-only FUSE mount. A visitor's view,
page size and thumbnail size choices are remembered in the browser and override the share defaults; `sort` and `order`
are not remembered per visitor, so the share default applies whenever the share page URL has no sort or order

#### share_files
share_id - share whose exposed files are limited to the listed files; a share without share files exposes the whole replica  
file_id - shared inventory file; it must belong to the inventory of the share replica  

#### share_users
user_id - nullable only when anonymous is true
anonymous - true for anonymous share permissions, false for authenticated user permissions

#### users
username - unique login name, for example username or email  
name - display name  
status - active, deleted  

#### roles
status - active, deleted

#### permissions
resource - users, shares, inventories, nodes, settings (permissions to manage inventories implies permission to manage replicas)
action - read, create, update, delete; settings supports read and update only

#### settings
key - application-managed setting key
value - application-managed setting value

#### user_logs
Audit log of user authentication and user management actions. Rows are append-only and have no foreign keys, so
they outlive the users, roles and nodes they reference.  
timestamp - time the action happened, assigned by the node where the entry originates  
action - create, update, delete, login, logout, token_refresh, token_revoke, token_expired  
success - action outcome  
message - optional details, for example `failed login for username jsmith: bad password` or the changed fields;
password values are never logged  
user_id - optional user the action was performed on; for a successful login, refresh or logout it equals action_user_id  
role_id - optional role the action was performed on  
action_user_id - optional user who performed the action; empty for failed logins and failed token refreshes  
source_address - optional client IP address (TCP peer address; forwarded headers are ignored). For share auth relayed
by a storage node, the client address observed by that storage node  
node_id - `app.node_id` of the node where the action originated: the coordinator process, or, for share auth relayed
by a storage node, the node identified by its node access token; not a reference to `nodes`

The coordinator logs:
- user login, token refresh and logout through `AuthService`, from the Admin API, the dashboard and the storage-node
  sharing API and sharing UI (in storage-only mode share login, refresh and logout reach the coordinator through the
  node-authenticated Node Control API `/node/users/auth/*` endpoints, and are logged with the client address and the
  storage node `node_id`)
- failed logins (unknown user, inactive user, bad password), failed refreshes, and refreshes with an expired refresh
  token (`token_expired`)
- user and role create, update and delete. A user update writes one row for field changes, one `update` row with
  `role_id` per role added or removed, and a `token_revoke` row when a password or status change revokes refresh
  tokens. A role update writes one row that includes added and removed permissions
- failed user and role mutations, including `403` permission denials on `/users` and `/roles`; unauthenticated
  requests are not logged

Log rows are written in the same transaction as the logged change. If a log row cannot be written, the action fails.
Node authentication and storage-node events are not logged in `user_logs`.

#### share_logs
Append-only audit log of changes to shares and share permissions. It has no foreign keys, so entries outlive the shares
and users they refer to.

id - primary key  
timestamp - time of the action, assigned by the node where the entry originates  
action - one of `create`, `update`, `delete`  
success - action outcome  
message - optional details, e.g. `name: holiday -> summer; link regenerated; files added: 1`  
share_id - optional share the action was performed on; empty for a failed create  
user_id - optional user whose share permissions changed; empty for share field changes  
anonymous - true when the entry describes a change of anonymous share permissions  
action_user_id - optional user who performed the action  
source_address - optional client IP address (TCP peer address; forwarded headers are ignored)  
node_id - `app.node_id` of the coordinator process that created the entry; not a reference to `nodes`

The coordinator logs share create, update and delete from the Admin API and the dashboard:
- create writes a `create` row with the initial share fields, one `update` row per user with permissions
  (`permissions set: …`) and one `update` row with `anonymous = true` when anonymous permissions are set
- update writes one row for share field changes (name, status, expiration, link created/regenerated/removed, changed
  property keys, files added/removed or switched to/from the whole replica), one row per user whose permissions changed
  (`permissions added/removed`, `access granted`, `access revoked`) and one anonymous row for anonymous permission
  changes; an update that changes nothing writes no row
- delete writes a `delete` row
- failed mutations, including validation errors and `403` permission denials; unauthenticated requests are not logged

The share `link_hash` is never written to `share_logs`. Log rows are written in the same transaction as the logged
change; if a log row cannot be written, the action fails. The automatic daily expiry of anonymous share access is not
logged.

#### share_access_logs
Append-only log of access to shares on storage nodes. Entries are created on the storage node, buffered in the local
node log file and uploaded to the coordinator in batches (see [Node logs](#node-logs)). It has no foreign keys.

id - node-assigned log id, unique per node across all node log types; primary key together with `node_id`  
node_id - node where the access happened, taken from the node access token on upload; not a reference to `nodes`  
timestamp - time of the access, assigned by the storage node  
action - one of `list`, `read`, `upload`, `update`, `delete`  
success - access outcome  
message - optional failure reason, e.g. `share not found`, `share delete permission required`, `invalid token`  
share_id - optional share; empty when the share or public link could not be resolved  
file_id - optional file; empty for share-level actions and uploads  
path - optional file path at the time of access  
user_id - optional authenticated user; empty for anonymous access and failed authentication  
anonymous - true for access through a public share link  
source - `http` (sharing API and sharing UI) or `fuse` (FUSE-mounted shares)  
bytes - optional bytes sent (`read`) or received (`upload`, `update`) for successful transfers  
source_address - optional client IP address as seen by the storage node (TCP peer address)  
received_at - time the coordinator stored the entry

Logged:
- `list`: share details and share file listing for a specific share, and the sharing UI share and public link pages;
  listing all shares of a user is not logged
- `read`: file content download; for FUSE, one entry per opened file, written when the file is closed, with the
  bytes read
- `upload`, `update`, `delete`: file operations on editable shares
- failed access, including unknown links, expired or missing shares, missing permissions and invalid tokens

Not logged: previews, thumbnails and `HEAD` requests. Each request is logged separately, so one sharing UI page view
can produce several entries. The share `link_hash` is never logged.

#### node_log_cursors
Per-node upload cursor for node logs.

node_id - primary key; the storage node  
last_id - highest node log id the coordinator has processed for the node, including rejected lines  
updated_at - time of the last cursor change

#### inventory_logs
History of successful inventory changes made through the Coordinator Admin API (including the dashboard). Failed
attempts are not logged. Rows reference other tables with foreign keys; inventories, users and nodes are only deleted
logically, so referenced rows always exist.

id - primary key  
timestamp - time of the change  
action - one of `create`, `update`, `delete`  
message - optional details, e.g. `created inventory name=photos type=folder`, `name: photos -> pictures`,
`permissions added: update`, `access granted: read`, `access revoked`  
inventory_id - changed inventory, references `inventories`  
user_id - optional user whose inventory permissions changed, references `users`; empty for inventory field changes  
action_user_id - optional user who made the change, references `users`  
source_address - optional client IP address (TCP peer address; forwarded headers are ignored)

Inventory create writes a `create` row and one row per user with permissions (`permissions set: …`); the replica
created with the inventory gets a `create` row in `replica_logs`. Inventory update writes one row for field changes and
one row per user whose permissions changed. An update that changes nothing writes no row.

#### replica_logs
History of successful replica changes made through the Coordinator Admin API (including inventory create, which
creates the first replica). Failed attempts are not logged.

id - primary key  
timestamp - time of the change  
action - one of `create`, `update`, `delete`  
message - optional details, e.g. `created replica node=node-a type=filesystem uri=/data/a upstream=none
storage_profile=none follow_symlinks=false`, `status: active -> deleted; follow_symlinks: false -> true`,
`deleted replica uri=/data/a`  
replica_id - changed replica, references `replicas`  
inventory_id - inventory of the replica, references `inventories`  
replica_node_id - node the replica is assigned to, references `nodes`  
action_user_id - optional user who made the change, references `users`  
source_address - optional client IP address (TCP peer address; forwarded headers are ignored)

Replica file status changes (`PATCH /replicas/{id}/files/{file_id}`) and admin commands are not logged.

#### node_logs
History of successful node changes made through the Coordinator Admin API. Failed attempts and automatic changes
(heartbeat status, node login updates) are not logged.

id - primary key  
timestamp - time of the change  
action - one of `create`, `update`, `delete`  
message - optional details, e.g. `created node status=offline address=http://node-a:8081 sharing_enabled=true`,
`address: … -> …; secret changed`, `deleted node status: offline -> revoked`  
node_id - changed node, references `nodes`  
action_user_id - optional user who made the change, references `users`  
source_address - optional client IP address (TCP peer address; forwarded headers are ignored)

The node secret is never logged; a secret change is recorded only as `secret changed`.

Rows of `inventory_logs`, `replica_logs` and `node_logs` are written in the same transaction as the change; if a row
cannot be written, the change fails.

## Operation
### Communication between nodes

All node communication is coordinator-centric.  
Storage nodes do not directly coordinate replication state between themselves.  
The coordinator is the authoritative source of inventory state, replica state and replication decisions.

Storage nodes initiate all coordinator communication themselves, which allows nodes to operate behind NAT or private networks without requiring inbound connectivity from the coordinator.

#### Node startup
When a storage service starts, it:
1. Reads coordinator URL, node ID and node secret from configuration
2. Authenticates against the coordinator node control API
3. Retrieves assigned replicas, assigned shares and required runtime state from the coordinator
4. Establishes a WebSocket connection and starts periodic heartbeats and token refresh
5. Scans and starts monitoring local replicas
6. Processes coordinator commands and starts replica recovery checks

The storage service does not persist authoritative replication state locally.  
After restart, all required runtime state is rebuilt from the coordinator.

Replica scan and watcher initialization failures are local to the affected replica: they are logged and do not
restart node authentication or prevent other replicas from initializing. Authentication and retrieval of required
coordinator state must still succeed. Failed replicas are retried every 30 seconds in memory, with repeated identical
recovery errors suppressed in logs. Recovery refreshes coordinator file state before scanning and restarting watches.

Storage services track active watcher state by replica ID in volatile runtime state. A `scan_replica` command starts
the replica watcher when one is not already running, allowing newly-created replica assignments to be monitored
without restarting the storage service. Every replica creation or update creates a durable `refresh_state` command
for the responsible storage node: a full refresh on creation, a refresh scoped to the replica on update or deletion.
After refreshing its assignments, the storage service stops watchers for replicas whose current status is `deleted`.

The same `refresh_state` command refreshes assigned share state from `/node/shares`. Shares not returned by the
coordinator are removed from storage-node memory. Share create, update and delete operations, anonymous access
expiry and files added to a subset share by an upload create a durable `refresh_state` command scoped to the share
replica for the node assigned to it. No local database or durable cache is used for sharing state.

#### Heartbeat
Storage services periodically report heartbeat information to the coordinator using 
[/nodes endpoint of the Coordinator Node Control API](api.md#nodes-endpoint-1)

The coordinator updates node runtime state such as:
- last_seen
- current node address
- heartbeat interval
- online, unreachable or offline status

The coordinator checks node status every five seconds and when WebSocket connections open or close:
- an active WebSocket connection makes the node `online`
- without an active WebSocket connection, a heartbeat no older than twice the reported interval makes the node `unreachable`
- without an active WebSocket connection, an older heartbeat or missing heartbeat data makes the node `offline`
- `disabled` and `revoked` nodes are not changed automatically

Heartbeat response can also contain pending orchestration tasks and the node log cursor (`logs.last_id`, see
[Node logs](#node-logs)).

The tasks field acts as a fallback delivery mechanism when the WebSocket connection is unavailable.

After updating the checking-in node state, the coordinator checks active replicas assigned to that node. If a replica
has pending `replica_files` and no pending `reconcile_replica` command for that destination replica, the coordinator
creates a new reconcile command. Failed, completed and canceled commands do not block creation.

#### Node logs
Storage nodes record share access (see `share_access_logs`) in a local JSON lines file (`logs.path`, default
`/tmp/replica_logs.jsonl`) and upload it to the coordinator in gzip-compressed batches of up to 1000 lines every
`logs.upload_interval` through [POST /nodes/logs](api.md#post-nodeslogs). Every line has a `type`, so other node log
types can use the same file and upload.

- Log ids are assigned by the node and are unique per node across all log types. After startup the node waits for
  the first heartbeat, which returns the coordinator log cursor, and continues from the higher of the cursor and the
  last id in the local file. Events before that are held in memory (up to 10000) and written once the ids are known.
- The upload response returns the cursor after the upload. Lines up to it are confirmed and removed from the local file
  by rewriting it with the remaining lines.
- The coordinator rejects invalid and duplicate lines individually and stores the rest; rejected lines are written to
  the node application log and not sent again. The node retries a batch only after transport or coordinator errors.
- If a heartbeat cursor is lower than the confirmed id while no upload is in flight (for example after a coordinator
  database restore), the node re-sends lines that are still in its local file.
- Logging is best-effort and never blocks share access. The local file is not authoritative state.

Coordinator + storage mode uses the same local file and upload as a standalone storage node.

#### WebSocket orchestration channel
After authentication, the storage service establishes a WebSocket connection to the coordinator.

The WebSocket connection is initiated by the storage service, so it can be maintained even when the node is behind NAT.
The coordinator considers a node online while at least one WebSocket connection for that node is active.

The coordinator uses the WebSocket to send command to the storage service, such as:

- start replica scan
- refresh replica state
- start replication task
- cancel replication task
- request detailed status

Data from storage node to the coordinator, such as:

- heartbeat
- replica scan results
- local replica file change reports
- task progress
- task completion

Continues to use the HTTP API.

#### Replica change reporting
Storage services periodically scan assigned replicas.

When local file changes are detected, the storage service reports:
- file path
- operation type
- BLAKE3 content hash
- size
- modification timestamp
- optional file-type specific metadata extracted while the hash was calculated (see [File metadata](#file-metadata))
to the coordinator.

The coordinator validates the reported change, updates authoritative inventory state and determines whether 
replication actions are required on other replicas.

For a multi-directional replica (`upstream_replica_id = null`), local changes are authoritative only for files where 
that replica is already synchronized to the current inventory version. 
A replica file with `pending`, `changed`, `conflict` or `error` status, or with an older version, is not allowed to 
change authoritative inventory state for that file. 
This prevents a newly-created multidirectional replica from reporting missing files as deletes before its initial 
reconciliation has completed.

For a downstream replica (`upstream_replica_id != null`), reported local changes never update `inventory_files` or
`file_journal`. Changes to known active inventory files mark only the reporting `replica_files` rows as `pending` and
create a `reconcile_replica` command sourced from the configured upstream. Unknown paths, including paths that only
match deleted inventory files, are included in the command for deletion from the downstream replica. Downstream
replicas are also scanned on storage-service startup so local changes made while the service was stopped are repaired.
 
Storage services do not independently decide global synchronization state.  

#### File metadata
Besides the identity metadata in `inventory_files`, the coordinator stores file-type specific metadata in
`file_metadata` for the share viewer, for example camera capture time, image dimensions or media duration. It is never
used for file identity, change detection or replication.

Metadata is extracted by the storage service only when it calculates a file BLAKE3 hash anyway: on scans and watcher
events that rehash a file, and on subset share uploads. Extraction never adds a file transfer. Streamed content (S3,
SFTP, uploads) is extracted from the first and last 1 MiB captured while hashing; filesystem replicas read the local
file directly. Content whose metadata lies outside the captured ranges, for example a large MP4 `moov` box in the middle
of a remote file, gets no metadata for those values. Extraction failures are logged and never fail a scan. Replication
destinations do not extract metadata, because identical content already has it on the coordinator.

Files whose hash is reused from coordinator state (unchanged size and modification time) are not rehashed, so files
that existed before metadata extraction can be backfilled using `scan_replica` with `force_rescan: true`.
A backfill creates no file version and no reconciliation. When a report stores metadata for a file that had none,
the coordinator creates a `refresh_state` command scoped to each other active replica of the inventory, so their
storage nodes reload that replica's file list and serve the new metadata. The reporting node already reloads its
own replica after the report.

The storage service sends the entries with the change report. The coordinator validates them and, when the report
creates a new file version, replaces the file's metadata with the reported entries. A report with the same content
identity only fills metadata of a file that has none. Downstream and non-authoritative reports never change metadata.
The node replica file list returns metadata as a key/value map, and the storage-node share viewer uses it for sorting
by `taken` and `duration`.

Canonical keys and value types:

| key | value_type | source | description |
|---|---|---|---|
| capture_time | time | exif, mp4 | EXIF DateTimeOriginal (or DateTimeDigitized), MP4/MOV creation time |
| capture_offset | text | exif, mp4 | capture time zone offset such as `+02:00` when known; MP4 creation time is `+00:00` |
| width, height | int | image, exif, mp4 | image or video dimensions in pixels |
| orientation | int | exif | EXIF orientation 1-8 |
| camera_make, camera_model | text | exif | camera make and model |
| gps_lat, gps_lon | float | exif | GPS position in decimal degrees |
| duration_ms | int | mp4, mp3, flac | media duration in milliseconds |
| artist, album, title | text | tags | audio tags (ID3, MP4, FLAC, Ogg) |

Value formats: `int` is a plain decimal integer, `float` a decimal number with `.`, `time` is
`YYYY-MM-DDTHH:MM:SS` without a zone (the offset, when known, is in `capture_offset`), `bool` is `true` or `false`, and
`text` is at most 512 bytes. Supported formats are JPEG, PNG, GIF, WebP, BMP, TIFF and TIFF-based RAW, HEIF/HEIC/AVIF,
MP4/MOV/M4A, MP3, FLAC and Ogg.

#### Data transfer between nodes
The coordinator orchestrates replication, but actual file transfer is performed between storage services.

When replica B requires a newer file version from replica A:
1. Replica A reports updated file state to coordinator
2. Coordinator updates authoritative inventory state
3. Coordinator marks replica B as pending
4. Coordinator assigns replication task to replica B
5. Replica B retrieves file data from replica A or another synchronized replica
6. Replica B verifies transferred file hash and size
7. Replica B reports successful synchronization to coordinator

Before serving a transfer, the source storage service refreshes the requested replica's coordinator-backed file
metadata once when its local runtime state is missing the file or does not contain the requested synchronized version.
For filesystem replicas, transferred content is written to a temporary file while its size and BLAKE3 hash are
calculated. The temporary file replaces the destination atomically only when both values match authoritative inventory
metadata; otherwise it is removed and the existing destination is preserved. The destination treats transfer
`404 Not Found`, `409 Conflict`, and filesystem integrity mismatches as transient and retries them using the configured
bounded exponential backoff. Before retrying, it refreshes the complete pending file metadata from the coordinator so
a newer inventory version, hash, size, path or deletion state replaces the stale reconciliation snapshot. A stale
version reported while marking the file synchronized is handled the same way. Exhausted transfer `404` and `409`
responses leave the replica file `pending` so a later command can retry with fresh source selection and a new transfer
token. Exhausted integrity or permanent filesystem failures mark the replica file `error`.
The destination replica watcher is restored after reconciliation succeeds or fails.

For S3 replicas, incoming replication content is staged in a local temporary file while calculating its BLAKE3 hash.
The staged size and hash must match authoritative inventory metadata before `PutObject` uploads those same bytes.
A mismatch leaves the existing S3 object untouched and uses the existing integrity-mismatch retry handling.
The temporary file is cleaned up on success or failure. Verification requires no additional S3 download; it verifies
the upload input rather than rereading the stored object. Ordinary unverified writes retain their existing behavior.

For filesystem and SFTP replicas with `follow_symlinks` enabled, scans and change reports use a file symlink's target metadata
and content. Replicated updates are written to the target while preserving the symlink. Replicated deletes remove the
symlink itself without removing its target. Directory symlinks are ignored.

Depending on deployment topology, file transfer can happen:
- directly between storage node
- through VPN or overlay network such as Tailscale or ZeroTier
- through temporary relay or shared storage

The coordinator is responsible only for orchestration and authoritative state management, 
not for transferring the actual file contents.
#### Coordinator + storage mode
In coordinator + storage mode, coordinator and storage service run inside the same application process.

The storage component still behaves like a normal storage node:

- authenticates through the internal API
- retrieves state from the coordinator
- reports heartbeat
- establishes WebSocket connection
- receives orchestration tasks from the coordinator

This keeps storage-node behavior consistent between:

- storage-only deployments
- coordinator + storage deployments

In storage-only mode, `/api/share/auth/login` and `/api/share/auth/refresh` are relayed to coordinator
`/node/users/auth/login` and `/node/users/auth/refresh` so clients can obtain and refresh normal user tokens without
the storage node validating passwords, storing tokens or minting tokens. `/api/share/auth/me` is resolved through
coordinator node-control token introspection. In coordinator + storage mode, `/api/admin/auth/*` and
`/api/share/auth/*` coexist because they are in separate namespaces.

Deleted replicas may still be returned to storage nodes as runtime assignments. Storage nodes use deleted replica records to stop or avoid runtime work, but they do not scan, watch, reconcile, report files for, or fetch replica file lists for deleted replicas. Physical files for deleted replicas are not removed by storage nodes.

#### Coordinator commands
Here is the description of each command type and the payload that the coordinator can send to the storage node:

Coordinator commands are durable rows in the coordinator database. A command is assigned to exactly one storage node
through `commands.node_id` and is delivered to that node through the WebSocket orchestration channel or, as a fallback,
in the heartbeat response. Delivery does not remove or mutate the command. The storage node reports the final command
status back to the coordinator.

Command statuses:
- `pending` - command is waiting to be processed by the assigned storage node
- `completed` - storage node finished the command successfully
- `failed` - storage node attempted the command and reported an error
- `canceled` - command was canceled and should not be processed

Only `pending` commands are delivered to storage nodes.

##### `refresh_state`
Refreshes storage-node runtime state from the coordinator.

Payload:
```json
{ "replica_id": 4 }
```

Payload fields:
- `replica_id` - optional replica ID; when omitted or `0` (payload `{}`), the command refreshes the whole node

Without `replica_id`, the storage node reloads assigned replicas, assigned shares and other coordinator-owned runtime
state. It also stops watchers for replicas that are no longer active runtime work, including replicas whose status is
`deleted`.

With `replica_id`, the storage node performs the same refresh for that replica only: it reloads the replica
assignment, replaces the shares of that replica with those returned by `/node/shares`, reloads the replica file list
(cleared for inactive replicas), reloads node configuration, stops that replica's watcher when it is no longer active
runtime work and reconciles FUSE mounts. A replica no longer returned by the coordinator is removed from runtime
state. If the replica is neither in runtime state nor returned by the coordinator, the node performs a full refresh.
Like the full refresh, it does not start watchers.

The coordinator creates `refresh_state` commands after changes that affect storage-node assignments or share state:
- full refresh: replica creation, including the default replica of a new inventory
- refresh scoped to the replica: replica update or deletion; share create, update or delete; anonymous share access
  expiry; files added to a subset share by an upload; metadata backfill of an unchanged file, for every other active
  replica of the inventory

##### `refresh_config`
Refreshes coordinator-managed runtime configuration on the storage node.

Payload: empty

The storage node reloads node-visible configuration from the coordinator, such as sharing configuration and encrypted
storage profile data. The command does not carry the configuration values directly; it tells the node to fetch current
configuration through the node-control API.

##### `scan_replica`
Starts or requests a scan of one assigned replica.

Payload:
```json
{ "replica_id": 4, "force_rescan": false }
```

Payload fields:
- `replica_id` - required replica ID assigned to the receiving storage node
- `force_rescan` - optional boolean, defaults to false; rereads and rehashes all files in the scan scope,
  bypassing coordinator hash reuse and starting with fresh backend hash caches

The storage node refreshes local state if needed, verifies that the replica is active, scans the replica contents and
reports discovered file changes to the coordinator. For a folder inventory, this scan discovers the initial file set.
For an existing replica, it detects local creates, updates and deletes for coordinator validation.

With `force_rescan: true`, the scan extracts metadata even when file size and modification time are unchanged.
Unchanged content from a synchronized, current base replica fills metadata only if the inventory file has none,
without a version bump or replication. Existing metadata is preserved. Downstream replicas do not backfill metadata.
Detected creates, content changes and deletions follow the normal replica change reporting rules, including version
bumps and replication for authoritative base changes, rejection of stale base changes, and downstream repair.
File-set scope, symlink policy and removable-media safeguards remain in effect. The inventory dashboard's Rescan
button queues this command for the selected active replica through `POST /commands` with type `scan_replica` and payload containing its `replica_id` and `force_rescan: true`.

The coordinator creates `scan_replica` commands when a new default replica must be scanned and can also use this
command to start watching a newly assigned replica without restarting the storage service.

##### `reconcile_replica`
Applies authoritative inventory state to a destination replica.

Payload:
```json
{
  "source_node_address": "https://192.168.1.15:8080",
  "source_node_id": "node_laptop",
  "source_replica_id": 3,
  "destination_replica_id": 4,
  "transfer_token": "<signed-jwt>",
  "delete_relative_uris": []
}
```

Payload fields:
- `source_node_address` - required base URL of the storage node that can serve the source replica data
- `source_node_id` - required node ID that owns the source replica
- `source_replica_id` - required source replica ID
- `destination_replica_id` - required destination replica ID assigned to the receiving storage node
- `transfer_token` - required short-lived replica-scoped token authorizing source-to-destination file transfer
- `delete_relative_uris` - optional list of relative paths to delete from a downstream replica before or during reconciliation

The receiving storage node stops the destination replica watcher during reconciliation, stores the transfer token in
memory for the destination replica, refreshes runtime state, copies pending files from the source replica through the
source storage node transfer API, verifies hash and size, and reports synchronization results to the coordinator.

For downstream replicas, the configured upstream replica is the only valid source. For base replicas, the coordinator
selects a synchronized source from other active base replicas in the same inventory.

`delete_relative_uris` is used for downstream replicas when local unknown files must be removed because downstream
replicas are not authoritative sources for inventory changes.

### Creating a new inventory
When an inventory is created, the coordinator creates the logical inventory record and its first/default replica.  
The default replica is the initial physical location from which the inventory content is discovered.  
The creation process differs slightly depending on whether the inventory represents a folder or a selected file set.  

#### Folder inventory
For a folder inventory, the supplied URI represents the inventory root and is stored unchanged as the default replica URI.

Example:
```
Inventory URI:
/data/photos

Replica URI:
/data/photos
```

The storage service recursively scans the entire folder tree under the replica URI and reports all discovered files to 
the coordinator.  
The coordinator creates `inventory_files`, `file_journal` and `replica_files` records based on the discovered content.
Every discovered file starts at version `1`.  

#### File-set inventory

For a file inventory, the request supplies one or more file URIs. Absolute filesystem paths and local `file://` URIs
are normalized to unified `file://` URIs. S3 file URIs must belong to one bucket. SFTP file URIs must share host, port
and URI username. Different backends cannot be mixed in one inventory.

Example:
```
File URIs:
/data/photos/album/img001.jpg
/data/photos/album/subfolder/img002.jpg
```

The coordinator finds the deepest common directory or S3 prefix:
```
Replica URI:
file:///data/photos/album

Inventory file relative_uris:
img001.jpg
subfolder/img002.jpg
```

Before the storage service performs its first scan, the coordinator creates a placeholder entry for every selected file:

```
inventory_files
file_id  inventory_id  relative_uri          version  status
------------------------------------------------------------
10       1             img001.jpg            0        active
11       1             subfolder/img002.jpg  0        active
```

A matching synchronized placeholder is also created:

```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           0        synchronized
11       A           0        synchronized
```

Version `0` indicates that the file is known to exist logically, but its metadata has not yet been collected from the storage service.

The first scan is restricted to the expected `relative_uri` values. Missing selected files are reported as deleted
because the coordinator cannot inspect storage-node files while creating the inventory.

When the storage service reports the file metadata:

* size
* BLAKE3 hash
* created timestamp
* modified timestamp

the coordinator updates the existing placeholder entry and records the initial creation event.

Each discovered file version becomes `1`, exactly as if it had just been discovered in a folder inventory.

#### Example: creating a folder inventory

##### 1) User requests inventory creation

For example:

```
inventory name: Photos
default replica node: A
folder uri: /data/photos
```

##### 2) Coordinator inserts `inventories`

```
inventories
id  name    type    status
--------------------------
1   Photos  folder  active
```

This says:

Inventory 1 exists as a logical dataset.

##### 3) Coordinator creates default replica

```
replicas
id  inventory_id  node_id  uri           type        status  upstream_replica_id
--------------------------------------------------------------------------------
A   1             node-1   /data/photos  filesystem  active  null
```

This says:

Replica A is the first physical location for inventory 1.

At this point, no files have necessarily been indexed yet.

##### 4) Storage service scans default replica

The storage service responsible for replica A scans `/data/photos`.

For every discovered file it calculates:

* relative URI
* size
* hash
* modification timestamp

Example discovered files:

| relative_uri     | size  | hash  |
| ---------------- | ----- | ----- |
| img001.jpg       | size1 | hash1 |
| album/img002.jpg | size2 | hash2 |

##### 5) Coordinator inserts `inventory_files`

For each discovered file:

```
inventory_files
file_id  inventory_id  relative_uri       version  status  created  modified  size  hash
-----------------------------------------------------------------------------------------
10       1             img001.jpg         1        active  time_1   time_3    125   hash1
11       1             album/img002.jpg   1        active  time_2   time_4    256   hash2
```

This says:

These are the authoritative logical files currently known for the inventory.

Each starts at version `1`.

##### 6) Coordinator inserts `file_journal`
For each discovered file:
```
file_journal
id   file_id  inventory_id  replica_id  version  action   timestamp
--------------------------------------------------------------------
101  10       1             A           0        created  event_time
102  11       1             A           0        created  event_time
```

Version in `file_journal` is the old version on which action has been performed.

Version `0` means the file did not exist before the creation event.

##### 7) Coordinator inserts `replica_files`
For each discovered file on replica A:
```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           1        synchronized
11       A           1        synchronized
```

This says:

Replica A already has the current version of these files.

##### 8) Final state after inventory creation
```
inventories
id  name    type    status
--------------------------
1   Photos  folder  active

replicas
id  inventory_id  node_id  uri           type        status  upstream_replica_id
--------------------------------------------------------------------------------
A   1             node-1   /data/photos  filesystem  active  null

inventory_files
file_id  inventory_id  relative_uri       version  status  created  modified  size  hash
-----------------------------------------------------------------------------------------
10       1             img001.jpg         1        active  time1    time3     125   hash1
11       1             album/img002.jpg   1        active  time2    time4     256   hash2

replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           1        synchronized
11       A           1        synchronized
```

#### Example: creating a file-set inventory

##### 1) User requests inventory creation
```
inventory name: Album highlights
default replica node: A
file uris: /data/photos/album/cover.jpg, /data/photos/album/subfolder/feature.jpg
```

##### 2) Coordinator inserts `inventories`
```
inventories
id  name              type  status
----------------------------------
2   Album highlights  file  active
```

##### 3) Coordinator creates default replica
```
replicas
id  inventory_id  node_id  uri                        type        status  upstream_replica_id
---------------------------------------------------------------------------------------------
B   2             node-1   file:///data/photos/album  filesystem  active  null
```

##### 4) Coordinator creates placeholder files
```
inventory_files
file_id  inventory_id  relative_uri           version  status
-------------------------------------------------------------
20       2             cover.jpg              0        active
21       2             subfolder/feature.jpg  0        active
```

##### 5) Coordinator creates placeholder replica state
```
replica_files
file_id  replica_id  version  status
------------------------------------------
20       B           0        synchronized
21       B           0        synchronized
```

##### 6) Storage service scans expected files
The storage service checks only:
```
cover.jpg
subfolder/feature.jpg
```

and reports its metadata.

##### 7) Coordinator updates file metadata and creates initial version
```
inventory_files
file_id  inventory_id  relative_uri           version  status  created  modified  size  hash
---------------------------------------------------------------------------------------------
20       2             cover.jpg              1        active  time1    time2     512   hashX
21       2             subfolder/feature.jpg  1        active  time1    time2     256   hashY
```

```
file_journal
id   file_id  inventory_id  replica_id  version  action   timestamp
--------------------------------------------------------------------
201  20       2             B           0        created  event_time
202  21       2             B           0        created  event_time
```

```
replica_files
file_id  replica_id  version  status
------------------------------------------
20       B           1        synchronized
21       B           1        synchronized
```

##### 8) Final state after inventory creation
The resulting state is identical to a folder inventory containing those selected files, except unrelated files under
the common replica prefix are excluded. The selected file entries existed as version `0` placeholders before the
first scan completed.

#### Important note
During inventory creation, the default replica is not `pending`.  
It is the source from which the initial inventory state is built.  
The default replica starts as `synchronized`.  
Additional replicas created later start as `pending` because they must receive the already-known inventory content 
from an existing synchronized replica.  

### Creating a new replica
This explains what happens when a new replica is created for an existing inventory.  

#### 1) Initial state
```
inventory_files
file_id  version  status  created  modified  size   hash
---------------------------------------------------------
10       3        active  time1    time3     size1  hash1
11       3        active  time2    time4     size2  hash2

replicas
id  inventory_id  node_id  uri           type        status  upstream_replica_id
--------------------------------------------------------------------------------
A   1             node-1   /data/photos  filesystem  active  null

replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           3        synchronized
11       A           3        synchronized
```

#### 2) Coordinator create new replica
```
replicas
id  inventory_id  node_id  uri                 type     status  upstream_replica_id
-----------------------------------------------------------------------------------
B   1             node-2   s3://bucket/photos  storage  active  null
```

#### 3) Coordinator populates `replica_files` for the new replica
```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           3        synchronized
11       A           3        synchronized
10       B           0        pending
11       B           0        pending
```
This says:  
A replica is up to date.  
B replica needs update.  

#### 4) Coordinator creates `reconcile_replica` command
The coordinator finds destination replica by searching `replica_files.status = pending` and determines source replica:  
For downstream replicas (`upstream_replica_id != null`), the upstream replica is the only valid source.  
For base replicas (`upstream_replica_id == null`), candidates must belong to the same inventory, be base replicas, 
be active, not be replica B, and have synchronized `replica_files` with versions above the pending destination versions. 
Same-node candidates are preferred first, then candidates on the most recently seen node.  
The coordinator sends `reconcile_replica` command with payload that tells the destination storage node which source to 
use and includes a short-lived replica-scoped transfer token.  
[reconcile_replica command description](#reconcile_replica)

#### 5) File data is transferred
Storage service copies actual data:  
replica A path -> replica B path

Then verifies:  
`hash == inventory_files.hash && size == inventory_files.size`

#### 6) Coordinator marks replica B synchronized
Final state after successful transfer:
```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           3        synchronized
11       A           3        synchronized
10       B           3        synchronized
11       B           3        synchronized
```

### File replication between replicas
When multiple replicas exist, this is what happens if you update file on one replica:  
1. Detect local change on replica A
2. Record authoritative logical change
3. Mark other replicas as needing update
4. Transfer file data
5. Mark target replica synchronized

Concrete table usage:  
#### 1) Initial state
```
inventory_files
file_id  version  status  modified  size  hash
----------------------------------------------
10       3        active  time      size  hash

replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           3        synchronized
10       B           3        synchronized
```
#### 2) Storage service on replica A detects file changed
It calculates: new_hash , new_size , modified_time  
Then reports this to coordinator.  

#### 3) Coordinator updates `inventory_files`
```
inventory_files
file_id  version  status  modified  size      hash
------------------------------------------------------
10       4        active  new_time  new_size  new_hash
```
This says:  
The authoritative current version of this file is version 4.  

#### 4) Coordinator inserts `file_journal`
```
file_journal
id   file_id  inventory_id  replica_id  version  action   timestamp
-------------------------------------------------------------------
101  10       1             A           3        updated  new_time 
```

#### 5) Coordinator updates `replica_files`
```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           4        synchronized
10       B           3        pending
```
This says:  
A has the current version.  
B still has an old version and needs update.  

#### 6) Coordinator creates `reconcile_replica` command
The coordinator finds destination replica by searching `replica_files.status = pending` and determines source replica:  
For downstream replicas (`upstream_replica_id != null`), the upstream replica is the only valid source.  
For base replicas (`upstream_replica_id == null`), candidates must belong to the same inventory, be base replicas, 
be active, not be replica B, and have synchronized `replica_files` with versions above the pending destination versions. 
Same-node candidates are preferred first, then candidates on the most recently seen node.  
The coordinator sends `reconcile_replica` command with payload that tells the destination storage node which source to
use and includes a short-lived replica-scoped transfer token.  
[reconcile_replica command description](#reconcile_replica)

#### 7) File data is transferred
The destination storage service retrieves data directly from the selected source storage service and writes it to replica B.
  
Filesystem and S3 destinations verify:
`hash == inventory_files.hash && size == inventory_files.size`  

#### 8) Coordinator marks replica B synchronized
Replica B reports version 4. The coordinator verifies it is still current and marks replica B synchronized.
Final state after successful transfer:  
```
replica_files
file_id  replica_id  version  status
------------------------------------------
10       A           4        synchronized
10       B           4        synchronized

inventory_files
file_id  version  status  modified  size      hash
------------------------------------------------------
10       4        active  new_time  new_size  new_hash
```

### Removable replica availability
Removable replicas use the filesystem backend. A missing root directory/drive, an unreadable root, or an empty root
is treated as unavailable. Empty means no directory entries other than internal temporary write files; a subdirectory
counts as an entry. This is deliberately a heuristic, not mount or device identity verification.

Unavailable removable replicas are not scanned, reported as emptied, written to, or used to serve file content.
Existing coordinator inventory and replica file state is preserved. Reconciliation commands can fail while the medium
is absent, but absence does not mark pending files as permanent errors. The existing coordinator heartbeat scheduling
retries pending reconciliation; storage nodes do not select sources or schedule replication independently.

Every 30 seconds, removable replicas are checked and rescanned using fresh coordinator file state, even when a watcher
exists. This detects reconnection and changes on network mounts without relying solely on filesystem notifications.
Failed or replaced-root watchers are rebuilt. Recovery scans, watcher reports and reconciliation are serialized per
replica so recovery cannot restart a watcher during reconciliation. Scans retain the existing pending-file safeguards
and base/downstream authority rules. Watcher events for removable replicas trigger a guarded scan rather than directly
turning a possibly stale disappearance event into a deletion report.

Removable scans check the root before and after scanning and discard results if it becomes unavailable or changes.
Writes and deletes require a present, nonempty root and use an opened directory handle; they do not recreate a missing
replica root. Writes recheck the root before publishing the completed temporary file. Transfer and sharing operations
use their existing error responses when removable content is unavailable; no availability fields or statuses are added
to the API or database.

The empty-root rule intentionally prevents propagation of deleting the final local entry. It also means a genuinely
empty removable destination cannot receive its initial replication until it contains an entry. A nonempty directory
left behind after unmounting cannot be distinguished from mounted media by this heuristic. Availability checks reduce
removal races but cannot guarantee detection of every mount change during a filesystem operation.

### SFTP storage

SFTP replicas use type `storage`, an `sftp://host[:port]/absolute/path` URI, and a named
`storage_profile`. The profile may come from the coordinator or local configuration. The remote root must already exist. Files transfer through the assigned storage node.
Writes require `posix-rename@openssh.com`: verified temporary files replace their destinations only after size/hash
checks succeed. Symlink targets may be outside the root, subject to remote account permissions, as with filesystem replicas.
Profiles are distributed encrypted; referenced key and known-hosts files must exist on the assigned node. A local
profile overrides the entire coordinator profile with the same name. Example configuration:

```yaml
storage:
  profiles:
    archive:
      type: sftp
      username: backup
      private_key_file: /etc/replica/ssh/archive_ed25519
      known_hosts_file: /etc/replica/ssh/known_hosts
```

Use an unencrypted private key readable only by the service account, with its public key in the remote account's
`authorized_keys`; host keys must be provisioned in `known_hosts`.
Password/agent authentication is not supported in this version. Optional URI usernames must match the profile username.
Every configured storage profile must explicitly set `type` to `s3` or `sftp`; missing or unsupported types fail configuration validation. Local profiles take precedence over coordinator profiles with
matching names. Profile fields also accept `STORAGE_PROFILES_<NAME>_<FIELD>` environment overrides. Restart after local
profile changes. The admin form accepts profile names that exist only on the assigned node.
