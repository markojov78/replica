# API

This document is split into:
- Coordinator Admin API under `/api/admin/`
- Coordinator Node Control API under `/node/`
- Storage Transfer API under `/transfer/`
- Storage Sharing API under `/api/share/` and anonymous public links under `/s/`

API versioning is implemented through the `X-API-Version` request header. Supported values are `1` and `v1`.

Protected endpoints expect:

```http
Authorization: Bearer <access_token>
X-API-Version: 1
```

## Coordinator Admin API
This API is exposed ont he coordinator and used to manage nodes, inventories, replicas, shares, users and roles.  

Base path for the endpoints in this section is `/api/admin`.

### / endpoint
#### GET /
Returns service metadata for the authenticated user.  
  
Example response:
```json
{
  "service": "Replica",
  "version": "1.0.0",
  "commit": "abc1234",
  "build_date": "2026-05-19T07:56:21Z",
  "node_id": "node-1",
  "coordinator": false,
  "storage": true
}
```

Possible errors:  
- `401` missing authenticated user  

### /auth endpoint

Authentication is token-based.

Current token model:
- `access_token` is a signed JWT
- `refresh_token` is an opaque random token
- protected endpoints use `Authorization: Bearer <access_token>`
- access tokens are validated by JWT signature and expiration
- refresh tokens are stored server-side only as a hash
- refresh tokens are rotated on successful refresh
- logout revokes the current refresh-token session

Expiration behavior:
- `access_token_expires_at` is the JWT expiration time returned to the client
- once the access token expires, protected endpoints return `401`
- `refresh_token_expires_at` is the server-side refresh-session expiration
- once the refresh token expires, `/auth/refresh` returns `401`

#### POST /auth/login
Authenticates a user and returns a new token pair.

Behavior:
- validates `username` and `password`
- returns a signed JWT access token
- returns a new opaque refresh token
- creates a refresh-token session on the server

Request body:
- `username` required
- `password` required

Example request:

```json
{
  "username": "marko",
  "password": "secret"
}
```

Example response:

```json
{
  "user_id": 1,
  "access_token": "access-token-value",
  "refresh_token": "refresh-token-value",
  "access_token_expires_at": "2026-04-07T12:30:00Z",
  "refresh_token_expires_at": "2026-04-07T20:30:00Z"
}
```

Possible errors:
- `400` invalid JSON payload
- `401` invalid username or password
- `403` inactive user
- `503` coordinator unavailable when called on a storage-only node

#### POST /auth/refresh
Exchanges a refresh token for a new token pair.
The refresh token is rotated on success, so the old refresh token becomes invalid.

Behavior:
- hashes the provided refresh token and looks up the matching server-side session
- rejects invalid, expired, or already revoked refresh tokens
- revokes the old refresh-token session
- returns a new JWT access token
- returns a new opaque refresh token

Request body:
- `refresh_token` required

Example request:

```json
{
  "refresh_token": "refresh-token-value"
}
```

Example response:

```json
{
  "user_id": 1,
  "access_token": "new-access-token-value",
  "refresh_token": "new-refresh-token-value",
  "access_token_expires_at": "2026-04-07T13:00:00Z",
  "refresh_token_expires_at": "2026-04-07T21:00:00Z"
}
```

Possible errors:
- `400` invalid JSON payload
- `401` invalid token
- `401` expired token

#### POST /auth/logout
Revokes the current authenticated session identified by the bearer access token.
Because access tokens are stateless JWTs, logout revokes the corresponding refresh-token session in storage rather than deleting the access token itself.

Request contract:
- no request body
- still uses `Authorization: Bearer <access_token>`

Behavior:
- parses and validates the bearer JWT
- identifies the current refresh-token session from the JWT
- revokes that session in server storage

Example request:

```http
POST /api/admin/auth/logout
Authorization: Bearer access-token-value
X-API-Version: 1
```

Successful response:
- `204 No Content`

Possible errors:
- `401` invalid token

#### GET /auth/me
Returns the currently authenticated user with expanded roles and permissions.

Example request:

```http
GET /api/admin/auth/me
Authorization: Bearer access-token-value
X-API-Version: 1
```

Example response:

```json
{
  "id": 1,
  "username": "marko",
  "name": "Marko",
  "status": "active",
  "roles": [
    {
      "id": 1,
      "name": "admin",
      "description": "Administrator",
      "status": "active",
      "permissions": [
        {
          "id": 1,
          "resource": "users",
          "actions": "read"
        }
      ]
    }
  ]
}
```

Possible errors:
- `401` missing authenticated user

### /users endpoint

All `/users` endpoints require the matching `users` permission for the requested action.

#### GET /users
Returns a paginated list of users.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`

Example response:
```json
{
  "items": [
    {
      "id": 1,
      "username": "marko",
      "name": "Marko",
      "status": "active",
      "roles": [
        {
          "id": 1,
          "name": "admin",
          "description": "Administrator",
          "status": "active",
          "permissions": [
            {
              "id": 1,
              "resource": "users",
              "actions": "read"
            }
          ]
        }
      ]
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /users/{id}
Returns a single user.

Example response:
```json
{
  "id": 1,
  "username": "marko",
  "name": "Marko",
  "status": "active",
  "roles": [
    {
      "id": 1,
      "name": "admin",
      "description": "Administrator",
      "status": "active",
      "permissions": [
        {
          "id": 1,
          "resource": "users",
          "actions": "read"
        }
      ]
    }
  ]
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` user not found

#### POST /users
Creates a user.

Request body:
- `username` required
- `name` optional
- `password` required
- `role_ids` optional

Example request:
```json
{
  "username": "marko",
  "name": "Marko",
  "password": "secret",
  "role_ids": [1, 2]
}
```

Response contains updated user object.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` roles not found
- `400` invalid user status
- `409` user with the same username already exists

#### PATCH /users/{id}
Updates a user.

Request body fields are optional:
- `username`
- `name`
- `password`
- `status`
- `role_ids` is provided, it replaces the user's roles.
- `add_role_ids` add roles
- `remove_role_ids` remove exiting roles

Example request:
```json
{
  "name": "Updated Name",
  "add_role_ids": [3]
}
```

Response contains updated user object.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` user not found
- `404` roles not found
- `400` invalid user status
- `409` user with the same username already exists

#### DELETE /users/{id}
Soft-deletes a user by setting its status to `deleted`.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` user not found

### /roles endpoint

All `/roles` endpoints currently use the `users` permission resource for authorization.
Role permissions may include the `users`, `shares`, `inventories`, `nodes`, and `settings` resources. The `settings`
resource supports `read` and `update`; the other resources support `read`, `create`, `update`, and `delete`.

#### GET /roles
Returns a paginated list of roles.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`

Example response:

```json
{
  "items": [
    {
      "id": 1,
      "name": "admin",
      "description": "Administrator",
      "status": "active",
      "permissions": [
        {
          "id": 1,
          "resource": "users",
          "actions": "read"
        },
        {
          "id": 2,
          "resource": "inventories",
          "actions": "update"
        }
      ]
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /roles/{id}
Returns a single role.

#### POST /roles
Creates a role.

Request body:
- `name` required
- `description` optional
- `permissions` required array of `{resource, action}`

Example request:

```json
{
  "name": "inventory-manager",
  "description": "Can manage inventories",
  "permissions": [
    {
      "resource": "inventories",
      "action": "read"
    },
    {
      "resource": "inventories",
      "action": "update"
    }
  ]
}
```

#### PATCH /roles/{id}
Updates a role.

Request body fields are optional:
- `name`
- `description`
- `status`
- `permissions`

If `permissions` is provided, it replaces the current permissions.

#### DELETE /roles/{id}
Soft-deletes a role by setting its status to `deleted`.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` role not found
- `400` invalid role status
- `400` invalid permissions
- `409` role already exists

### /config endpoint
All `/config` endpoints require the matching `settings` permission for the requested action.
The config endpoint manages user-changeable configuration overrides persisted in the coordinator database.
This endpoint does not expose or modify bootstrap configuration required for application startup, such as database connection settings, node secrets, JWT secrets, coordinator URLs, node IDs, or HTTP listen addresses.
Only user-changeable configuration keys are accepted, other keys are rejected.

Effective configuration is resolved in this order:

1. built-in defaults
2. local config file and environment values
3. database-persisted user overrides

Database-persisted overrides affect coordinator runtime configuration and are propagated to storage nodes through the coordinator node-control API.

#### GET /config
Returns all known user-changeable configuration values as key-value pairs.

Example response:
```json
{
  "items": [
    {
      "key": "sharing.thumbnail_sizes",
      "value": [128, 256, 512]
    },
    {
      "key": "sharing.thumbnail_default_size",
      "value": 256
    },
    {
      "key": "sharing.thumbnails_generate_for_video",
      "value": true
    },
    {
      "key": "sharing.video_inline_max_size_mb",
      "value": 25
    },
    {
      "key": "sharing.video_playback_enabled",
      "value": true
    }
  ]
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission

#### PATCH /config
Creates or updates one or more database-persisted configuration overrides.
```json
{
  "items": [
    {
      "key": "sharing.thumbnail_default_size",
      "value": 512
    },
    {
      "key": "sharing.video_inline_max_size_mb",
      "value": 50
    }
  ]
}
```
Behavior:
- request must contain at least one item
- every key must be a known user-changeable configuration key
- every value is validated according to the key-specific type and validation rules
- all provided updates are applied atomically
- omitted keys remain unchanged
- updated values are persisted in the coordinator database
- coordinator runtime configuration is refreshed after persistence
- a durable `refresh_config` command is created for all storage nodes

Example response:
```json
{
  "items": [
    {
      "key": "sharing.thumbnail_sizes",
      "value": [128, 256, 512]
    },
    {
      "key": "sharing.thumbnail_default_size",
      "value": 512
    },
    {
      "key": "sharing.thumbnails_generate_for_video",
      "value": true
    },
    {
      "key": "sharing.video_inline_max_size_mb",
      "value": 50
    },
    {
      "key": "sharing.video_playback_enabled",
      "value": true
    }
  ]
}
```
Validation rules:
- `sharing.thumbnail_sizes` must be a non-empty list of unique positive integers
- `sharing.thumbnail_default_size` must be a positive integer and must exist in `sharing.thumbnail_sizes`
- `sharing.thumbnails_generate_for_video` must be boolean
- `sharing.video_inline_max_size_mb` must be a positive integer size in megabytes
- `sharing.video_playback_enabled` must be boolean

Possible errors:
- `400` invalid JSON payload
- `400` empty config update
- `400` unknown configuration key
- `400` invalid configuration value
- `401` missing authenticated user
- `403` missing required permission

#### DELETE /config
Deletes all database-persisted configuration overrides.  
After deletion, effective configuration falls back to local config file, environment values, and built-in defaults.

Behavior:
- deletes only database-persisted user-changeable configuration overrides
- does not modify local config files
- does not modify environment variables
- does not modify bootstrap configuration
- coordinator runtime configuration is refreshed after deletion
- a durable `refresh_config` command is created for all storage nodes

Successful response:
`204 No Content`

Possible errors:
- `401` missing authenticated user
- `403` missing required permission

#### DELETE /config/{key}
Deletes one database-persisted configuration override.

After deletion, the selected key falls back to local config file, environment value, or built-in default.

Example request:
```http request
DELETE /api/admin/config/sharing.thumbnail_default_size
Authorization: Bearer access-token-value
X-API-Version: 1
```

Behavior:
- key must be a known user-changeable configuration key
- deletes only the database-persisted override for the selected key
- operation is idempotent
- local config files and environment variables are not modified
- coordinator runtime configuration is refreshed after deletion
- a durable `refresh_config` command is created for all storage nodes

Successful response:
`204 No Content`

Possible errors:
- `400` unknown configuration key
- `401` missing authenticated user
- `403` missing required permission

### /commands endpoint
Command listing, retrieval and status updates require the matching `nodes` permission.
Command creation validates the payload and required permission according to the command type.
Commands are durable orchestration tasks created by the coordinator and assigned to storage nodes.
Commands are normally processed automatically by storage nodes through the WebSocket orchestration channel or
heartbeat responses. The admin API exposes commands primarily for monitoring, debugging and administrative recovery.

#### POST /commands
Creates a durable command. Validation and authorization depend on `type`; currently only `scan_replica` is supported.
Other command types, including other existing internal command types, are rejected.

Request body:
```json
{
  "type": "scan_replica",
  "payload": { "replica_id": 4, "force_rescan": true }
}
```

- `type` is required.
- `payload` is a required object whose fields depend on the command type.
- For `scan_replica`, `replica_id` is a required positive integer identifying an active replica in an active inventory.
  `force_rescan` is an optional boolean defaulting to false. Unknown fields and invalid value types are rejected.
- `scan_replica` requires `inventories:update`, using the same authorization rules as updates to the target replica.
  `nodes:create` or `nodes:update` alone does not permit creation of this command. Both base and downstream replicas
  are supported.
- The coordinator derives `node_id` from the replica and sets the command status to `pending`; clients cannot choose
  the receiving node or command status.

Returns `201 Created` with the command in the same representation used by `GET /commands/{id}`.
The persisted payload contains `replica_id` and `force_rescan`. Delivery uses the existing WebSocket/heartbeat
mechanism; creation does not mean execution has completed. Scan behavior and replica authority rules are defined in
[scan_replica](application.md#scan_replica). Existing GET/PATCH command permissions are unchanged.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` replica not found
- `400` unsupported command type
- `400` invalid command payload
- `400` invalid replica status
- `409` inventory is deleted
- `422` request schema validation failed

#### GET /commands
Returns a paginated list of commands.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `node_id` optional
- `type` optional, filter by command type:
  - `refresh_state`
  - `refresh_config`
  - `scan_replica`
  - `reconcile_replica`
- `status` optional, filter by command status:
  - `pending`
  - `completed`
  - `failed`
  - `canceled`
- `created_after` optional RFC3339 timestamp
- `created_before` optional RFC3339 timestamp
- `sort` optional, can be `id`, `created_at`, `updated_at`, default `id`
- `order` optional, `asc` or `desc`, default `asc`

Example response:
```json
{
  "items": [
    {
      "id": 7,
      "node_id": "node-a",
      "type": "reconcile_replica",
      "status": "pending",
      "payload": {
        "source_node_address": "https://node-b:8080",
        "source_node_id": "node-b",
        "source_replica_id": 3,
        "destination_replica_id": 4,
        "transfer_token": "<signed-jwt>",
        "delete_relative_uris": []
      },
      "created_at": "2026-05-21T11:59:00Z",
      "updated_at": "2026-05-21T11:59:00Z",
      "last_error": null
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `400` invalid command type
- `400` invalid command status
- `400` invalid date filter
- `400` invalid `sort`, `order`, `page`, or `count` value

#### GET /commands/{id}
Returns a single command.

Example response:
```json
{
  "id": 7,
  "node_id": "node-a",
  "type": "scan_replica",
  "status": "failed",
  "payload": {
    "replica_id": 1
  },
  "created_at": "2026-05-21T11:59:00Z",
  "updated_at": "2026-05-21T12:05:00Z",
  "last_error": "connection timeout"
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` command not found

#### PATCH /commands/{id}
Updates the status of a command.

This endpoint is intended for administrative recovery when automatic command processing cannot proceed.

Allowed status transitions:
- `failed` → `pending`
- `failed` → `canceled`
- `pending` → `completed`
- `pending` → `canceled`

All other transitions are rejected.

Request body:
- `status` required

Example request:
```json
{
  "status": "pending"
}
```

Example response:
```json
{
  "id": 7,
  "node_id": "node-a",
  "type": "reconcile_replica",
  "status": "pending",
  "payload": {
    "source_node_address": "https://node-b:8080",
    "source_node_id": "node-b",
    "source_replica_id": 3,
    "destination_replica_id": 4,
    "transfer_token": "<signed-jwt>",
    "delete_relative_uris": []
  },
  "created_at": "2026-05-21T11:59:00Z",
  "updated_at": "2026-05-21T12:15:00Z",
  "last_error": "connection timeout"
}
```

Behavior:
- only the command status is modified
- command payload is immutable
- changing a command back to `pending` re-delivers command again through the normal coordinator command delivery mechanism
- changing a command to `completed` does not perform the command; it only marks the command as completed
- changing a command to `canceled` prevents further delivery to storage nodes
- `last_error` is preserved when changing the command status

Possible errors:
- `400` invalid command status
- `400` invalid command status transition
- `401` missing authenticated user
- `403` missing required permission
- `404` command not found

### /nodes endpoint
All `/nodes` endpoints require the matching `nodes` permission for the requested action.

Node management is user-facing and intended for administrative workflows such as creating and maintaining nodes from the admin panel.

Behavior:
- node secrets are accepted only on create or update
- node secrets are stored hashed and are never returned by the API
- administrators may set node status to `disabled` or `revoked`
- administrators may re-enable a `disabled` or `revoked` node by setting its status to `offline`
- `online`, `unreachable` and `offline` transitions for other nodes are managed automatically
- `DELETE /nodes/{id}` is a soft delete that sets node status to `revoked`

#### GET /nodes
Returns a paginated list of nodes.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`

Example response:

```json
{
  "items": [
    {
      "id": "node-a",
      "status": "offline",
      "address": "http://node-a:8081",
      "interval": 600,
      "last_seen": "2026-05-20T12:00:00Z",
      "sharing_enabled": true,
      "version": "1.0.0",
      "commit": "7dc762c",
      "build": "2026-07-21T04:10:53Z"
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission

#### GET /nodes/{id}
Returns a single node.

Example response:
```json
{
  "id": "node-a",
  "status": "offline",
  "address": "http://node-a:8081",
  "sharing_enabled": false,
  "interval": 60,
  "last_seen": "2026-07-21T04:19:41Z",
  "version": "1.0.0",
  "commit": "7dc762c",
  "build": "2026-07-21T04:10:53Z"
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` node not found

#### POST /nodes
Creates a node.

Request body:
- `id` required
- `secret` required
- `address` optional
- `sharing_enabled` optional, default false
- `status` optional, defaults to `offline`
  - allowed values are `offline`, `disabled` and `revoked`

Example request:

```json
{
  "id": "node-a",
  "secret": "plaintext-node-secret",
  "address": "http://node-a:8081",
  "status": "offline",
  "sharing_enabled": true
}
```

Example response:

```json
{
  "id": "node-a",
  "status": "offline",
  "address": "http://node-a:8081",
  "sharing_enabled": true
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `409` node already exists

#### PATCH /nodes/{id}
Updates a node.

Request body fields are optional:
- `secret`
- `address`
- `status`
  - may be set to `disabled` or `revoked`
  - may be set to `offline` only to re-enable a `disabled` or `revoked` node
- `sharing_enabled`

Example request:

```json
{
  "status": "disabled",
  "address": "http://node-a-new:8081"
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` node not found
- `400` invalid node status

#### DELETE /nodes/{id}
Revokes a node by setting its status to `revoked`.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` node not found
- `400` invalid node status

### /inventories endpoint
All `/inventories` and inventory file endpoints require the matching `inventories` permission for the requested action.

#### GET /inventories
Returns a paginated list of inventories.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `status` optional, filter by inventory status: `active`, `deleted`

Example response:

```json
{
  "items": [
    {
      "id": 1,
      "name": "Vacation March 2026",
      "status": "online",
      "type": "folder",
      "replicas": [
        {
          "id": 1,
          "inventory_id": 1,
          "node_id": "node-1",
          "uri": "/home/username/images/Vacation March 2026",
          "status": "active",
          "type": "filesystem"
        }
      ],
      "user_permissions": [
        {
          "user_id": 15,
          "permissions": ["read", "update", "delete"]
        }
      ]
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /inventories/{id}
Returns a single inventory with its replicas.

#### POST /inventories
Creates an inventory together with its default replica.
Creating the default replica creates durable `scan_replica` and `refresh_state` commands for its storage node.
The default replica location must not overlap an active replica (see [/replicas endpoint](#replicas-endpoint)).

Request body:
- `name` required
- `node_id` required
- `user_permissions` optional per-user permissions for the inventory
- exactly one of `folder_uri` or `file_uris` is required
- `folder_uri` is a non-empty URI for a folder inventory
- `file_uris` is a non-empty list of unique absolute filesystem paths, local `file://` URIs, `s3://` object URIs, or `sftp://` file URIs
- `replica_type` required, could be `filesystem`, `storage` or `removable`
- `storage_profile` optional, storage profile name used by storage-backed replicas
- `follow_symlinks` optional, whether symbolic links are followed; defaults to `false`

Behavior:
- `folder_uri` creates a `folder` inventory, stores the URI unchanged as the default replica prefix, and discovers 
  files during the initial scan
- `file_uris` creates a `file` inventory representing a file set
- filesystem paths and local `file://` URIs are normalized to unified `file://` URIs; they may be mixed in one file set
- S3 file URIs in a file set must use the same bucket; SFTP files must share host, port and URI username. Backends cannot be mixed.
- `storage` replicas accept `s3://` or `sftp://` URIs; filesystem/removable replicas use local paths or `file://`.
- the deepest common directory/prefix becomes the default replica URI
- one active synchronized version-`0` placeholder is created for every requested file
- the initial scan is restricted to the placeholder relative URIs; missing files are reported as deleted
- `storage_profile` is valid only for replica type `storage`; otherwise the request is rejected with `400`.
- `follow_symlinks: true` is valid for `filesystem` replicas or `storage` replicas with an `sftp://` URI; otherwise the request is rejected with `400`.

Example requests:
```json
{
  "name": "Vacation March 2026",
  "node_id": "node-1",
  "folder_uri": "/home/username/images/Vacation March 2026",
  "user_permissions": [
    {
      "user_id": 15,
      "permissions": ["read", "update", "delete"]
    }
  ]
}
```

```json
{
  "name": "Album highlights",
  "node_id": "node-1",
  "file_uris": [
    "/home/username/images/album/file1.jpg",
    "file:///home/username/images/album/subfolder/file2.jpg"
  ]
}
```
#### PATCH /inventories/{id}
Updates an inventory.

Changing the inventory status to `deleted` is rejected with `409 inventory has active replicas` while any replica is
active.

Request body fields are optional:
- `name`
- `status`
- `user_permissions`

Behavior:   
user_permissions omitted: leave existing user permissions unchanged  
user_permissions provided: replace all explicit user permissions for this inventory/share  
user_permissions: []: remove all per-user permissions  

#### DELETE /inventories/{id}
Soft-deletes an inventory by setting its status to `deleted`.

Deletion is rejected while the inventory has any active replicas. Replicas are not automatically deleted.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` inventory not found
- `409` inventory has active replicas
- `400` invalid inventory status
- `400` invalid inventory type
- `400` invalid permissions
- `400` invalid inventory uri
- `400` invalid `storage_profile`
- `400` invalid `follow_symlinks` paremeter

### /inventories/{id}/files endpoint

This endpoint is read-only. Files are expected to be changed through replicas or shares.

#### GET /inventories/{id}/files
Returns a paginated list of files belonging to the inventory.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `status` optional, filter by inventory file status: `active`, `deleted`
- `path` optional, case-insensitive substring match on `relative_uri`
- `sort` optional, can be `id`, `name`, `size`, `created`, `modified`, default `id`
- `order` optional, `asc` or `desc`, default `asc`

Example response:

```json
{
  "items": [
    {
      "id": 10,
      "inventory_id": 1,
      "relative_uri": "album/img002.jpg",
      "status": "active",
      "size": 256,
      "hash": "d5bddda567cc62b99e5695704a399c6a",
      "version": 1,
      "created": "2026-05-19T12:00:00Z",
      "modified": "2026-05-19T12:00:00Z"
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /inventories/{id}/files/{file_id}
Returns a single file belonging to the inventory.

The response has the same fields as an item of `GET /inventories/{id}/files`, plus `metadata`: file-type specific
viewer metadata by canonical key (see [file metadata](application.md#file-metadata)). `metadata` is omitted when the
file has none.

Example response:

```json
{
  "id": 10,
  "inventory_id": 1,
  "relative_uri": "album/img002.jpg",
  "status": "active",
  "size": 256,
  "hash": "d5bddda567cc62b99e5695704a399c6a",
  "version": 1,
  "created": "2026-05-19T12:00:00Z",
  "modified": "2026-05-19T12:00:00Z",
  "metadata": {
    "capture_time": "2026-05-18T09:15:00",
    "capture_offset": "+02:00",
    "width": "6000",
    "height": "4000"
  }
}
```

Possible errors:
- `401` missing authenticated user
- `400` invalid `sort`, `order`, `page`, or `count` value
- `403` missing required permission
- `404` inventory or file not found

#### GET /inventories/{id}/files/{file_id}/log
Returns a paginated list of journal entries for a file belonging to the inventory.

Journal entries represent changes reported for the file by replicas.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `order` optional, `asc` or `desc`, default `asc`

Entries are ordered by `version`. The `order` parameter controls the version ordering.

Example response:

```json
{
  "items": [
    {
      "id": 42,
      "file_id": 10,
      "inventory_id": 1,
      "replica_id": 3,
      "version": 1,
      "action": "created",
      "timestamp": "2026-05-19T12:00:00Z"
    },
    {
      "id": 57,
      "file_id": 10,
      "inventory_id": 1,
      "replica_id": 3,
      "version": 2,
      "action": "updated",
      "timestamp": "2026-05-20T08:15:30Z"
    }
  ],
  "page": 1,
  "count": 20,
  "total": 2
}
```

Possible errors:
- `401` missing authenticated user
- `400` invalid `sort`, `order`, `page`, or `count` value
- `403` missing required permission
- `404` inventory or file not found

### /replicas endpoint

Replica management is exposed as a top-level endpoint. Authorization uses `inventories` permissions:
- `read` for reads
- `update` for create, update, and delete

Replica topology:
- `upstream_replica_id: null` means the replica is a base replica and may be treated as an authoritative source for local changes.
- `upstream_replica_id` set to another replica id means the replica is downstream/read-only from replication perspective.
- upstream replicas must be active, belong to the same inventory and a replica cannot reference itself as upstream.
- `sync_status` is computed from replica file statuses. Priority is `error`, then `conflict`, then `pending`, then `changed`; otherwise it is `synchronized` when all files are synchronized.

Replica locations must not overlap. Creating a replica, creating an inventory default replica or changing a deleted
replica to `active` is rejected with `409` when another active replica, of any inventory, uses the same location or one
inside or containing it. Filesystem locations are compared per node; `s3://` locations by bucket and key prefix and
`sftp://` locations by host, port and path, across all nodes. The error message identifies the conflicting replica,
node and URI, for example `Active replica 2 on node-a is already using overlapping location /data/photos`.

#### GET /replicas
Returns a paginated list of replicas filtered by optional query parameters.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `inventory_id` optional
- `node_id` optional
- `uri_prefix` optional
- `status` optional, filter by replica status: `active`, `deleted`

Example response:

```json
{
  "items": [
    {
      "id": 1,
      "inventory_id": 1,
      "node_id": "node-1",
      "uri": "/home/username/images/Vacation March 2026",
      "status": "active",
      "sync_status": "synchronized",
      "type": "filesystem",
      "upstream_replica_id": null,
      "storage_profile": "",
      "follow_symlinks": false
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /replicas/{id}
Returns a single replica.
The response includes the same replica fields as `GET /replicas`, including computed `sync_status`.

#### POST /replicas
Creates a replica.

Creating a replica for a deleted inventory is rejected with `409 inventory is deleted`.
Creating a replica also creates a durable `refresh_state` command for the responsible storage node, in addition to
the replica's initial scan or reconciliation command.

Request body:
- `inventory_id` required
- `node_id` required
- `uri` required
- `type` required, could be `filesystem`, `storage` or `removable`
- `upstream_replica_id` optional, nullable; when set, the new replica is downstream/read-only from replication perspective and must reference a replica in the same inventory
- `storage_profile` optional, storage profile name used by storage-backed replicas
- `follow_symlinks` optional, whether symbolic links are followed; defaults to `false`

`follow_symlinks: true` is valid for `filesystem` replicas or `storage` replicas with an `sftp://` URI; otherwise the request is rejected with `400`.

Example request:
```json
{
  "inventory_id": 1,
  "node_id": "node-2",
  "uri": "/mnt/backup/photos",
  "type": "filesystem",
  "upstream_replica_id": 1,
  "storage_profile": "",
  "follow_symlinks": false
}
```

#### PATCH /replicas/{id}
Updates a replica.

When the update changes replica state, the coordinator creates a durable `refresh_state` command scoped to the replica
(payload `{"replica_id": <id>}`) for the responsible storage node.

When `follow_symlinks` changes, the coordinator also creates a durable `scan_replica` command after `refresh_state`.
The responsible storage node processes `refresh_state` first, then scans the replica using the updated symlink behavior.

Changing a non-deleted replica status to `deleted` is rejected with `409 replica has active shares` while any share
linked to the replica has a status other than `deleted`.

Changing a deleted replica to a non-deleted status is rejected with `409 inventory is deleted` when its inventory is
deleted. Updates that leave the replica deleted remain allowed.

Changing a deleted replica to `active` is rejected with `409` when its location overlaps another active replica (see
[/replicas endpoint](#replicas-endpoint)).

Request body fields are optional:
- `type`
- `status`
- `upstream_replica_id`
- `storage_profile`
- `follow_symlinks`

The resulting replica state permits `follow_symlinks: true` for filesystem or SFTP storage replicas. A PATCH that would
violate this restriction is rejected with `400 follow_symlinks requires filesystem replica`.

#### DELETE /replicas/{id}
Soft-deletes a replica by setting its status to `deleted`.
Deletion is rejected with `409 replica has active shares` while any share linked to the replica has a status other
than `deleted`.
Deleting a replica creates a durable `refresh_state` command scoped to the replica for the responsible storage node so it
can stop runtime work, including its replica watcher.

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `404` replica not found
- `400` invalid replica status
- `400` invalid replica type
- `400` invalid replica uri
- `400` invalid replica upstream
- `409` inventory is deleted
- `409` replica has active shares
- `409` active replica location conflict

### /replicas/{id}/files endpoint

This endpoint is read-only. Files are expected to be changed through replica synchronization flows.

#### GET /replicas/{id}/files
Returns a paginated list of files belonging to the replica.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `status` optional, filter by replica file status: `changed`, `pending`, `synchronized`, `conflict`, `error`
- `version` optional, filter by exact replica file version
- `order` optional, `asc` or `desc`, default `asc`

Example response:
```json
{
  "items": [
    {
      "id": 10,
      "replica_id": 1,
      "version": 2,
      "status": "synchronized"
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /replicas/{id}/files/{file_id}
Returns a single file belonging to the replica.

Example response:
```json
{
  "id": 10,
  "replica_id": 1,
  "version": 2,
  "status": "synchronized"
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `400` invalid replica file status
- `400` invalid `order` value
- `404` replica or replica file not found

#### PATCH /replicas/{id}/files/{file_id}
Update replica file status

Example request:
```json
{ "status": "pending" }
```

Behavior:  
Accepted statuses are `pending` and `changed` (the latter is only allowed when the current status is `synchronized`).

Example response:
```json
{
  "id": 10,
  "replica_id": 1,
  "version": 2,
  "status": "pending"
}
```

Possible errors:
- `401` missing authenticated user
- `403` missing required permission
- `400` invalid replica file status
- `404` replica or replica file not found

### /shares endpoint
All `/shares` endpoints require the matching `shares` permission for the requested action.

A share exposes files of one replica. A replica can have multiple active shares. Share files limit a share to selected
files of its replica and are set with `file_ids` on `POST /shares` and `PATCH /shares/{id}`. `file_count` is the
number of share files: `0` means the whole replica is shared. Single-share responses (`GET /shares/{id}`, `POST` and
`PATCH`) also return `file_ids`; `GET /shares` returns only `file_count`.

Share files are inventory file IDs: a renamed or moved file drops out of the share, while a file deleted and restored
at the same path stays in it. Deleted files stay in the share until they are left out of a `file_ids` list. Uploads
to a share with selected files are added to the share by the storage node, so a `PATCH` built from an older file list
can remove them (last write wins).

#### GET /shares
Returns a paginated list of shares.

Query parameters:
- `page` optional, default `1`
- `count` optional, default `20`
- `status` optional, filter by share status: `active`, `deleted`
- `inventory_id` optional
- `replica_id` optional
- `node_id` optional
- `name` optional

Example response:
```json
{
  "items": [
    {
      "id": 1,
      "inventory_id": 1,
      "replica_id": 3,
      "name": "Vacation March 2026",
      "status": "active",
      "link_hash": "ImyZbX8zv0UrsCB7Rthq9R7nQMMKRyhT",
      "share_expiration": "2026-03-17T10:30:00Z",
      "properties": {
        "view": "grid",
        "page_size": 100,
        "thumbnail_size": 256,
        "theme": "dark",
        "sort": "taken",
        "order": "desc",
        "fuse_enabled": true
      },
      "file_count": 2,
      "user_permissions": [
        {
          "user_id": 15,
          "permissions": ["read", "create", "update", "delete"]
        },
        {
          "user_id": 12,
          "permissions": ["read"]
        }
      ],
      "anonymous_permissions": ["read"]
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /shares/{id}
Returns a single share.

Example response:
```json
{
  "id": 1,
  "inventory_id": 1,
  "replica_id": 3,
  "name": "Vacation March 2026",
  "status": "active",
  "link_hash": "ImyZbX8zv0UrsCB7Rthq9R7nQMMKRyhT",
  "share_expiration": "2026-03-17T10:30:00Z",
  "properties": {
    "view": null,
    "page_size": 100,
    "thumbnail_size": 256,
    "theme": null,
    "sort": null,
    "order": null,
    "fuse_enabled": null
  },
  "file_count": 2,
  "file_ids": [10, 11],
  "user_permissions": [
    {
      "user_id": 15,
      "permissions": ["read", "create", "update", "delete"]
    }
  ],
  "anonymous_permissions": ["read"]
}
```

#### POST /shares
Creates a share.

Request body:
- `replica_id` required
- `name` optional, defaults to inventory name
- `status` optional, defaults to `active`
  - allowed values are `active`, `deleted`
- `share_expiration` optional RFC3339 timestamp, defaults to `null`
- `generate_hash` optional boolean to generate new `link_hash`
- `user_permissions` optional, per-user permissions for the share
- `anonymous_permissions` optional permissions for anonymous users
- `file_ids` optional list of inventory file IDs; every file must be an active file of the replica's inventory
- `properties` optional share properties:
  - `view` optional, `grid` or `list`
  - `page_size` optional integer greater than `0`
  - `thumbnail_size` optional integer configured in `sharing.thumbnail_sizes`
  - `theme` optional, `light` or `dark`
  - `sort` optional default file sort of the share interface: `id`, `name`, `size`, `created`, `modified`, `taken`
    or `duration`
  - `order` optional default file order of the share interface: `asc` or `desc`
  - `fuse_enabled` optional boolean; when `true`, the storage node exposes the share as a read-only FUSE mount

Example request:
```json
{
  "replica_id": 3,
  "name": "Vacation March 2026",
  "share_expiration": "2026-03-17T10:30:00Z",
  "generate_hash": true,
  "properties": {
    "view": "grid",
    "page_size": 100,
    "thumbnail_size": 256,
    "theme": "dark",
    "sort": "taken",
    "order": "desc",
    "fuse_enabled": true
  },
  "file_ids": [10, 11],
  "user_permissions": [
    {
      "user_id": 15,
      "permissions": ["read", "create", "update", "delete"]
    },
    {
      "user_id": 12,
      "permissions": ["read"]
    }
  ],
  "anonymous_permissions": ["read"]
}
```

Behavior:
anonymous_permissions omitted or `[]`: do not set anonymous permissions
anonymous_permissions provided with permissions: create share with those anonymous permissions
properties omitted: create all property values as unset
properties provided: validate and store the provided property values; omitted property fields remain unset
file_ids omitted or `[]`: share the whole replica
file_ids provided with IDs: share only those files

Example response:
```json
{
  "id": 1,
  "inventory_id": 1,
  "replica_id": 3,
  "name": "Vacation March 2026",
  "status": "active",
  "link_hash": "ImyZbX8zv0UrsCB7Rthq9R7nQMMKRyhT",
  "share_expiration": "2026-03-17T10:30:00Z",
  "properties": {
    "view": "grid",
    "page_size": 100,
    "thumbnail_size": 256,
    "theme": "dark",
    "sort": "taken",
    "order": "desc",
    "fuse_enabled": true
  },
  "file_count": 2,
  "file_ids": [10, 11],
  "user_permissions": [
    {
      "user_id": 15,
      "permissions": ["read", "create", "update", "delete"]
    },
    {
      "user_id": 12,
      "permissions": ["read"]
    }
  ],
  "anonymous_permissions": ["read"]
}
```

#### PATCH /shares/{id}
Updates a share.

Request body fields are optional:
* `name`
* `status`
* `share_expiration`
* `generate_hash`
* `user_permissions`
* `anonymous_permissions`
* `properties`
* `file_ids`

Behavior:   
share_expiration omitted: leave existing share expiration unchanged  
share_expiration provided as RFC3339 timestamp: replace existing share expiration  
share_expiration provided as `null` or empty string: remove existing share expiration  
generate_hash omitted: leave existing `link_hash` value unchanged  
generate_hash: true: generate a new`link_hash` value  
generate_hash: false: remove existing `link_hash` value    
user_permissions omitted: leave existing user permissions unchanged  
user_permissions provided: replace all explicit user permissions for this inventory/share  
user_permissions: []: remove all per-user permissions  
anonymous_permissions omitted: leave existing anonymous permissions unchanged
anonymous_permissions provided: replace anonymous permissions with provided permissions
anonymous_permissions: []: remove all anonymous permissions
properties omitted: leave all existing property values unchanged
properties provided: merge the provided fields with the existing properties
properties field omitted: leave that property unchanged
properties field provided as `null`: clear that property
file_ids omitted: leave existing share files unchanged
file_ids provided: replace share files with provided files; files already in the share may be deleted, new files must
be active files of the replica's inventory
file_ids: []: remove all share files, so the share exposes the whole replica

Example request:
```json
{
  "name": "Vacation March 2026 - shared",
  "status": "active",
  "share_expiration": null,
  "generate_hash": true,
  "properties": {
    "view": null,
    "theme": "light"
  },
  "anonymous_permissions": []
}
```

Example response:
```json
{
  "id": 1,
  "inventory_id": 1,
  "replica_id": 3,
  "name": "Vacation March 2026 - shared",
  "status": "active",
  "link_hash": "ST7E4WQq-bNF9V26YmjpdJpZPzfdikEI",
  "share_expiration": null,
  "properties": {
    "view": null,
    "page_size": 100,
    "thumbnail_size": 256,
    "theme": "light",
    "sort": "taken",
    "order": "desc",
    "fuse_enabled": true
  },
  "file_count": 2,
  "file_ids": [10, 11],
  "user_permissions": [
    {
      "user_id": 15,
      "permissions": ["read", "create", "update", "delete"]
    }
  ],
  "anonymous_permissions": []
}
```

#### DELETE /shares/{id}
Soft-deletes a share by setting its status to `deleted`.

Successful response:
* `204 No Content`

Possible errors:
* `401` missing authenticated user
* `403` missing required permission
* `404` share not found
* `400` invalid share status
* `400` invalid share name
* `400` invalid share expiration
* `400` invalid share properties
* `400` invalid share files
* `400` invalid permissions
* `404` replica not found
* `409` replica is deleted

### /shares/{id}/files endpoint
Lists the share files with their inventory file metadata. Share files are set with `file_ids` on `POST /shares` and
`PATCH /shares/{id}`.

#### GET /shares/{id}/files
Requires share permission `read`. Returns a paginated list of share files, including deleted inventory files that are
still in the share. A share without share files returns an empty list.

Query parameters are the same as for [GET /inventories/{id}/files](#get-inventoriesidfiles): `page`, `count`,
`status`, `path`, `sort`, `order`.

The response has the same shape as `GET /inventories/{id}/files`.

## Storage Sharing API
This API is exposed on the storage node and used to access private aand public shares.  

Authenticated endpoints are exposed by storage nodes under `/api/share`.
Anonymous browser-friendly public endpoints are exposed under `/s`.

Storage nodes expose sharing authentication endpoints so a sharing UI can authenticate through the storage node without
knowing whether it is connected to a storage-only deployment or coordinator + storage deployment. In storage-only
mode, login, refresh and logout are relayed to the coordinator Node Control API `/node/users/auth/*` endpoints with the
node access token and the client address. In coordinator + storage mode, the local coordinator auth service is used
directly.

Storage nodes do not validate passwords locally, store user tokens server-side, mint user tokens, or receive
`AUTH_JWT_SECRET`.

Storage nodes do not persist share, user or permission state. They hydrate assigned shares from the coordinator `/node/shares` endpoint during startup and whenever a `refresh_state` command is processed; a `refresh_state` scoped to a replica replaces only the shares of that replica. Share create, update and delete create a `refresh_state` scoped to the share replica. The coordinator database remains the only source of truth.

Storage nodes do not receive `AUTH_JWT_SECRET` and do not validate normal user JWTs locally. For authenticated share access, a previously unseen bearer user access token is validated once through coordinator `POST /node/users/auth/validate`, then cached in volatile memory by token hash until the earlier of:
- the JWT expiration returned by the coordinator
- `auth.share_api_token_cache_duration`, default `5m`

When the cache entry expires, the storage node revalidates the token through the coordinator. If the coordinator is unavailable and the token is not already positively cached, the storage node returns `503`.

### /auth endpoint

#### POST /auth/login
Authenticates a user for storage sharing.

Storage-only behavior:
- relays the request to coordinator `POST /node/users/auth/login` with the node access token and the client address
  (`source_address`, taken from the connection remote address; forwarded headers are ignored)
- returns the coordinator response unchanged
- returns `400` for an invalid JSON payload

Coordinator + storage behavior:
- uses the local coordinator auth service directly

Request and response bodies match coordinator `POST /api/admin/auth/login`.

#### POST /auth/refresh
Refreshes a user token pair for storage sharing.

Storage-only behavior:
- relays the request to coordinator `POST /node/users/auth/refresh` with the node access token and the client address
  (`source_address`, taken from the connection remote address; forwarded headers are ignored)
- returns the coordinator response unchanged
- returns `400` for an invalid JSON payload

Coordinator + storage behavior:
- uses the local coordinator auth service directly

Request and response bodies match coordinator `POST /api/admin/auth/refresh`.

#### GET /auth/me
Returns the authenticated sharing user.

Authorization:
- `Authorization: Bearer <normal-user-access-token>` required

Storage-only behavior:
- validates the user access token through coordinator `POST /node/users/auth/validate`
- uses the in-memory positive validation cache when available

Coordinator + storage behavior:
- validates the user access token through the local coordinator auth service

Example response:
```json
{
  "user_id": 15,
  "username": "marko",
  "name": "Marko",
  "status": "active"
}
```

Possible errors:
- `401` missing, invalid or expired user access token
- `403` inactive user
- `503` coordinator unavailable for uncached token validation in storage-only mode

### /shares endpoint
#### GET /shares
Returns a paginated list of active shares on the current storage node where the authenticated user has read permission.

Authorization:
- `Authorization: Bearer <normal-user-access-token>` required

Query parameters:
* `page` optional, default `1`
* `count` optional, default `20`
* `status` optional, filter by share status: `active`, `deleted`
* `replica_id` optional
* `name` optional

Availability rules:
- share status must be `active`
- share expiration must be unset or in the future
- replica status must be `active`
- replica must belong to the authenticated storage node
- authenticated user must have share permission `read`

The response shape intentionally matches coordinator `GET /api/admin/shares`. Storage nodes still only return shares currently available from their local runtime state, so filters such as `status=deleted` return an empty page.

The `properties` object contains the same `view`, `page_size`, `thumbnail_size`, `theme`, `sort`, `order`, and `fuse_enabled` fields as the Coordinator Admin API. Unset fields are returned as `null`. `sort` and `order` are defaults of the share interface only; file listings of this API without `sort` or `order` keep sorting by `name`, ascending.

`file_count` has the same meaning as in the Coordinator Admin API: `0` for a whole-replica share, otherwise the
number of selected share files. File listings, content, previews, thumbnails, updates and deletes of a subset share
only include its selected files; other replica files return `404`.

Example response:
```json
{
  "items": [
    {
      "id": 1,
      "inventory_id": 1,
      "replica_id": 3,
      "name": "Vacation March 2026",
      "status": "active",
      "link_hash": "ImyZbX8zv0UrsCB7Rthq9R7nQMMKRyhT",
      "share_expiration": "2026-03-17T10:30:00Z",
      "properties": {
        "view": "grid",
        "page_size": 100,
        "thumbnail_size": 256,
        "theme": "dark",
        "sort": "taken",
        "order": "desc",
        "fuse_enabled": true
      },
      "file_count": 2,
      "user_permissions": [
        {
          "user_id": 15,
          "permissions": ["read"]
        }
      ],
      "anonymous_permissions": ["read"]
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

#### GET /shares/{id}
Returns one readable share from the current storage node.

The response includes the `properties` object. Unset property fields are returned as `null`.

Errors:
- `401` missing, invalid or expired user access token
- `403` authenticated user does not have share permission `read`
- `404` share does not exist, is inactive, is expired, or is not available on this storage node
- `503` coordinator unavailable for uncached token validation

### /shares/{id}/files endpoint
#### GET /shares/{id}/files
Returns files available for read through the share.

Query parameters:
- `name` optional, substring match on filename only, case-insensitive   
    for example:  
    `?name=photo`  
    matches:  
    `photo.jpg`  
    `album/photo2.png`  
- `path` optional, substring match on relative_uri part before filename (if any), case-insensitive  
    for example:  
    `?path=album`  
    matches:  
    `album/photo.jpg`  
    `other-album/photo2.png`
- `sort` optional, can be `id`, `name`, `size`, `created`, `modified`, `taken`, `duration`, default `id`
  - `taken` sorts by metadata `capture_time` (adjusted by `capture_offset` when present, otherwise treated as UTC) and
    falls back to `created` for files without a capture time
  - `duration` sorts by metadata `duration_ms`; files without a duration are listed last in both orders
- `order` optional, `asc` or `desc`, default `asc`
- `page` optional, default `1`
- `count` optional, default `20`

Behavior:  
- require read permission
- `name` and `path` filters apply before pagination, and the `total` is equal to the filtered result count
- in case of sorting ties results preserve existing order
- only returns files matching all of the following are returned:
  - `inventory_files.status = active`
  - local `replica_files` row exists for the share replica
  - `replica_files.status = synchronized`

The response shape intentionally matches coordinator list endpoints. Items include `metadata` with file-type specific
viewer metadata by canonical key (see [file metadata](application.md#file-metadata)); it is omitted for files without metadata.

Example response:
```json
{
  "items": [
    {
      "file_id": 10,
      "replica_id": 3,
      "inventory_id": 1,
      "relative_uri": "album/photo.jpg",
      "size": 12345,
      "hash": "blake3-hash",
      "inventory_status": "active",
      "inventory_version": 4,
      "replica_status": "synchronized",
      "replica_version": 4,
      "created": "2026-03-17T10:30:00Z",
      "modified": "2026-03-17T10:30:00Z",
      "metadata": {
        "capture_time": "2026-03-16T18:42:10",
        "width": "4032",
        "height": "3024"
      }
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

Errors:
- `400` invalid `sort`, `order`, `page`, or `count` value
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `404` share not found
- `503` coordinator unavailable for uncached token validation

#### POST /shares/{id}/files
Content-Type: multipart/form-data  

Request fields:
`relative_uri` required
`file` required

Example:
```shell
curl -X POST \
  "https://servername.com/api/share/shares/5/files" \
  -H "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI..." \
  -F "relative_uri=image.jpg" \
  -F "file=@/path/to/image.jpg"
```

Behavior:  
- Requires create permission.
- Allowed only for folder inventories.
- relative_uri must be relative, normalized, non-empty, and must not escape replica root.
- File must not already exist as active inventory file, including files of the replica outside a subset share.
- Storage node writes file to local replica.  
- For a subset share, the storage node immediately reports the file to the coordinator with `share_id`, which adds it
  to the share. If the coordinator is unavailable, the upload is refused; if the report fails, the written file is
  removed.

Response:  
`202` Accepted for processing  

Errors:  
- `400` invalid relative_uri / invalid multipart request
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `409` create not allowed for inventory of type file  / active file already exists under the same relative_uri
- `503` coordinator unavailable for uncached token validation or subset share upload  
- `502` coordinator did not register the uploaded file  
- `500` local storage write/delete failed  

#### DELETE /shares/{id}/files/{file_id}

Example:
```shell
curl -X DELETE \
  "https://servername.com/api/share/shares/5/files/123" \
  -H "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI..." \
  -H 'If-Match: "1"'
```

Behavior:  
- Requires delete permission.
- Allowed for folder and file inventories.
- file_id must belong to this share inventory.
- File must be active.
- Local replica file should be synchronized before delete.
- Storage node deletes local file.
- Storage node reports change to coordinator through existing replica watcher mechanism.    

Response:  
`204` No Content

For conflict safety, require client to pass expected version:
```http request
If-Match: "4"
```

Errors:  
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `404` share or file not found / unavailable on this storage node
- `409` version conflict / file not synchronized
- `428` missing If-Match
- `400` malformed If-Match
- `503` coordinator unavailable for uncached token validation
- `500` local storage write/delete failed

### /shares/{id}/files/{file_id}/content endpoint
#### GET /shares/{id}/files/{file_id}/content
Streams the unchanged original file content from the local replica storage.

Query parameters:
- `download` optional boolean, default `false`
  - when `false`, `Content-Disposition` is `inline`
  - when `true`, `Content-Disposition` is `attachment`
  - the returned file bytes are unchanged in both cases

Example:  
```http request
GET /api/share/shares/4/files/41/content
Authorization: Bearer access-token-value
X-API-Version: 1
```

Download example:
```http request
GET /api/share/shares/4/files/41/content?download=true
Authorization: Bearer access-token-value
X-API-Version: 1
```

Behavior:  
- Requires read permission.
- Always returns the unchanged original file content stored in the share replica.
- Content is streamed from the storage node that owns the share replica.
- Content is not proxied through the coordinator.
- Content is not fetched from other storage nodes in v1.
- The request identifies files by numeric file_id; raw filesystem paths are not accepted.
- Share must be active, not expired, and available on this storage node.
- Replica must be active.
- File must belong to this share inventory.
- File must be active.
- Local replica file must be synchronized.
- If the file is known but not synchronized locally, direct content access returns 409.
- Content-Type is detected from the file name and/or file content.
- Content-Disposition contains the original file name.
- When `download` is omitted or false, Content-Disposition is `inline`.
- When `download=true`, Content-Disposition is `attachment`.
- ETag identifies the served original file version.
- Range requests are supported when the underlying storage backend supports byte ranges.

Response:
```
200 OK
Content-Type: image/jpeg
Content-Length: 997667
ETag: "file-41-v24"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
Accept-Ranges: bytes
```

Download response:
```
200 OK
Content-Type: image/jpeg
Content-Length: 997667
ETag: "file-41-v24"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: attachment; filename="photo.jpg"
Accept-Ranges: bytes
```

Partial response when Range request is used:
```
206 Partial Content
Content-Type: image/jpeg
Content-Length: 1024
Content-Range: bytes 0-1023/997667
ETag: "file-41-v24"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
Accept-Ranges: bytes
```

Errors:  
- `400` malformed Range header
- `400` invalid `download` value
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` file not synchronized
- `416` requested range not satisfiable
- `503` coordinator unavailable for uncached token validation
- `500` local storage read failed

#### PUT /shares/{id}/files/{file_id}/content
Content-Type: application/octet-stream  

Example:
```shell
curl -X PUT \
  "https://servername.com/api/share/shares/6/files/208/content" \
  -H "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..." \
  -H 'If-Match: "4"' \
  -H "Content-Type: application/octet-stream" \
  --data-binary "@/path/to/file.txt"
```

Behavior:
- Requires update permission.
- Allowed for folder and file inventories.
- file_id must belong to this share inventory.
- File must be active.
- Local replica file should be synchronized before overwrite.
- Storage node replaces local content atomically where possible.

For conflict safety, require client to pass expected version:
```http request
If-Match: "4"
```

Response:  
`202` Accepted for processing  

Errors:  
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` version conflict / file not synchronized
- `428` missing If-Match
- `400` malformed If-Match
- `503` coordinator unavailable for uncached token validation
- `500` local storage write/delete failed

### /shares/{id}/files/{file_id}/preview endpoint
#### GET /shares/{id}/files/{file_id}/preview
Streams the best browser-viewable representation of the file selected by the storage node.

Example:
```http request
GET /api/share/shares/4/files/41/preview
Authorization: Bearer access-token-value
X-API-Version: 1
```

Behavior:
- Requires read permission.
- The storage node decides which representation is appropriate for preview based on file type and effective sharing configuration.
- The preview may be the unchanged original file when the original format is already suitable for browser viewing.
- The preview may be a generated derivative, for example a progressive JPEG generated from an original JPEG.
- Preview handling is centralized in the storage node so clients do not need file-type-specific preview selection logic.
- Preview content is streamed from the storage node that owns the share replica.
- Preview content is not proxied through the coordinator.
- Preview content is not fetched from other storage nodes in v1.
- The request identifies files by numeric file_id; raw filesystem paths are not accepted.
- Share must be active, not expired, and available on this storage node.
- Replica must be active.
- File must belong to this share inventory.
- File must be active.
- Local replica file must be synchronized.
- If the file is known but not synchronized locally, preview access returns 409.
- Content-Type describes the representation returned by the preview endpoint.
- Content-Disposition is `inline` and contains the original file name when applicable.
- ETag identifies the source file version and preview representation.
- Range requests may be supported when the selected preview representation can be served using byte ranges.

Example response for a generated JPEG preview:
```
200 OK
Content-Type: image/jpeg
ETag: "file-41-v24-preview"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
```

Errors:
- `400` malformed Range header
- `401` missing, invalid or expired user access token
- `403` missing required share permission
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` file not synchronized
- `415` preview unsupported for this file type
- `416` requested range not satisfiable
- `503` coordinator unavailable for uncached token validation
- `500` preview generation or local storage read failed

### /shares/{id}/files/{file_id}/thumbnail endpoint
#### GET /shares/{id}/files/{file_id}/thumbnail
Streams thumbnail content from the server.

Query parameters:
- `size` optional
  - if omitted, the configured default thumbnail size is used
  - if provided, the value must match one of the configured allowed thumbnail sizes

Example:
`GET /shares/17/files/125/thumbnail?size=256`

Behavior:
- Thumbnail response format is `image/jpeg` for generated thumbnail or `image/svg+xml` for generic thumbnail.
- Files exceeding automatic generation limits receive a generic SVG thumbnail.
- Thumbnail size must be one of the configured allowed thumbnail sizes.
- If `size` is omitted, the configured default thumbnail size is used.

Response:
```
200 OK
Content-Type: image/jpeg
Cache-Control: public, max-age=31536000, immutable
ETag: "file-125-v4-s256"
```

Errors:
- `400` invalid thumbnail size requested
- `401` missing, invalid or expired user access token
- `403` authenticated user does not have share permission read
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` file not synchronized
- `415` thumbnail generation unsupported for this file type
- `503` coordinator unavailable for uncached token validation or storage node temporarily lacks memory for thumbnail generation
- `500` thumbnail generation or local cache error

### Anonymous access

These endpoints are exposed by storage nodes under `/s`.
They require no `Authorization` header.

The public identifier is the share `link_hash`. It must be non-guessable and must not be the numeric share ID or share name. In v1, `public_id` is represented by `link_hash`; there is no separate `public_id` response field. Public access is enabled when `link_hash` is present and anonymous permissions include `read`; there is no separate `public_enabled` response field.

#### /s/{link_hash} endpoint
##### GET /s/{link_hash}
Returns the public share when:
- `link_hash` matches the share
- share status is `active`
- share expiration is unset or in the future
- replica status is `active`
- anonymous permissions include `read`

Errors:
- `404` unknown `link_hash`, missing `link_hash`, inactive share, expired share, inactive replica, or share not available on this storage node
- `403` matching public share exists but anonymous read is not allowed

#### /s/{link_hash}/files endpoint
##### GET /s/{link_hash}/files
Returns files available for read through the share.

Query parameters:
- `name` optional, substring match on filename only, case-insensitive   
  for example:  
  `?name=photo`  
  matches:  
  `photo.jpg`  
  `album/photo2.png`
- `path` optional, substring match on relative_uri part before filename (if any), case-insensitive  
  for example:  
  `?path=album`  
  matches:  
  `album/photo.jpg`  
  `other-album/photo2.png`
- `sort` optional, can be `id`, `name`, `size`, `created`, `modified`, `taken`, `duration`, default `id`
  - `taken` sorts by metadata `capture_time` (adjusted by `capture_offset` when present, otherwise treated as UTC) and
    falls back to `created` for files without a capture time
  - `duration` sorts by metadata `duration_ms`; files without a duration are listed last in both orders
- `order` optional, `asc` or `desc`, default `asc`
- `page` optional, default `1`
- `count` optional, default `20`

Behavior:
- require read permission
- `name` and `path` filters apply before pagination, and the `total` is equal to the filtered result count
- in case of sorting ties results preserve existing order
- only returns files matching all of the following are returned:
  - `inventory_files.status = active`
  - local `replica_files` row exists for the share replica
  - `replica_files.status = synchronized`

The response shape intentionally matches coordinator list endpoints. Items include `metadata` with file-type specific
viewer metadata by canonical key (see [file metadata](application.md#file-metadata)); it is omitted for files without metadata.

Example response:
```json
{
  "items": [
    {
      "file_id": 10,
      "replica_id": 3,
      "inventory_id": 1,
      "relative_uri": "album/photo.jpg",
      "size": 12345,
      "hash": "blake3-hash",
      "inventory_status": "active",
      "inventory_version": 4,
      "replica_status": "synchronized",
      "replica_version": 4,
      "created": "2026-03-17T10:30:00Z",
      "modified": "2026-03-17T10:30:00Z",
      "metadata": {
        "capture_time": "2026-03-16T18:42:10",
        "width": "4032",
        "height": "3024"
      }
    }
  ],
  "page": 1,
  "count": 20,
  "total": 1
}
```

Errors:
- `400` invalid `sort`, `order`, `page`, or `count` value
- `404` share or link_hash not found / unavailable / inactive / expired on this storage node

##### POST /s/{link_hash}/files
Content-Type: multipart/form-data

Request fields:
`relative_uri` required
`file` required

Example:
```shell
curl -X POST \
  "https://servername.com/s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files" \
  -F "relative_uri=image.jpg" \
  -F "file=@/path/to/image.jpg"
```

Behavior:
- Requires anonymous create permission.
- Allowed only for folder inventories.
- relative_uri must be relative, normalized, non-empty, and must not escape replica root.
- File must not already exist as active inventory file, including files of the replica outside a subset share.
- Storage node writes file to local replica.
- Subset share uploads behave as for `POST /api/share/shares/{id}/files`.

Response:  
`202` Accepted for processing  

Errors:  
- `400` invalid relative_uri / invalid multipart request
- `403` missing required share permission
- `404` share or link_hash not found / unavailable / inactive / expired on this storage node
- `409` create not allowed for inventory of type file / active file already exists under the same relative_uri
- `502` coordinator did not register the uploaded file
- `503` coordinator unavailable for subset share upload
- `500` local storage write/delete failed

##### DELETE /s/{link_hash}/files/{file_id}

Example:
```shell
curl -X DELETE \
  "https://servername.com/s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files/207" \
  -H 'If-Match: "1"'
```

Behavior:
- Requires anonymous delete permission.
- Allowed for folder and file inventories.
- file_id must belong to this share inventory.
- File must be active.
- Local replica file should be synchronized before delete.
- Storage node deletes local file.
- Storage node reports change to coordinator through existing replica watcher mechanism.  

For conflict safety, require client to pass expected version:
```http request
If-Match: "4"
```

Response:  
`204` No Content

Errors:
- `403` missing required share permission
- `404` share or file not found / unavailable on this storage node
- `409` version conflict / file not synchronized
- `428` missing If-Match
- `400` malformed If-Match
- `500` local storage write/delete failed

#### /s/{link_hash}/files/{file_id}/content endpoint
##### GET /s/{link_hash}/files/{file_id}/content
Streams the unchanged original file content from the local replica storage for public anonymous read access.

Query parameters:
- `download` optional boolean, default `false`
  - when `false`, `Content-Disposition` is `inline`
  - when `true`, `Content-Disposition` is `attachment`
  - the returned file bytes are unchanged in both cases

Example:
```http request
GET /s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files/207/content
X-API-Version: 1
```

Download example:
```http request
GET /s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files/207/content?download=true
X-API-Version: 1
```

Behavior:
- Requires anonymous read permission.
- Always returns the unchanged original file content stored in the share replica.
- Content is streamed from the storage node that owns the share replica.
- Content is not proxied through the coordinator.
- Content is not fetched from other storage nodes in v1.
- The request identifies files by numeric file_id; raw filesystem paths are not accepted.
- link_hash must match an active public share.
- Share must be active, not expired, and available on this storage node.
- Replica must be active.
- File must belong to this share inventory.
- File must be active.
- Local replica file must be synchronized.
- If the file is known but not synchronized locally, direct content access returns 409.
- Content-Type is detected from the file name and/or file content.
- Content-Disposition contains the original file name.
- When `download` is omitted or false, Content-Disposition is `inline`.
- When `download=true`, Content-Disposition is `attachment`.
- ETag identifies the served original file version.
- Range requests are supported when the underlying storage backend supports byte ranges.

Response:  
```
200 OK
Content-Type: image/jpeg
Content-Length: 997667
ETag: "file-207-v4"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
Accept-Ranges: bytes
```

Download response:
```
200 OK
Content-Type: image/jpeg
Content-Length: 997667
ETag: "file-207-v4"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: attachment; filename="photo.jpg"
Accept-Ranges: bytes
```

Partial response when `Range` request is used:  
```
206 Partial Content
Content-Type: image/jpeg
Content-Length: 1024
Content-Range: bytes 0-1023/997667
ETag: "file-207-v4"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
Accept-Ranges: bytes
```

Errors:
- `400` malformed Range header
- `400` invalid `download` value
- `403` matching public share exists but anonymous read is not allowed
- `404 `share or file not found / unavailable / inactive / expired on this storage node
- `409 `file not synchronized
- `416 `requested range not satisfiable
- `500 `local storage read failed

##### PUT /s/{link_hash}/files/{file_id}/content
Content-Type: application/octet-stream

Example:
```shell
curl -X PUT \
  "https://servername.com/s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files/207/content" \
  -H 'If-Match: "2"' \
  -H "Content-Type: application/octet-stream" \
  --data-binary "@/path/to/file.txt"
```

Behavior:
- Requires anonymous update permission.
- Allowed for folder and file inventories.
- file_id must belong to this share inventory.
- File must be active.
- Local replica file should be synchronized before overwrite.
- Storage node replaces local content atomically where possible.

For conflict safety, require client to pass expected version:  
```http request
If-Match: "4"
```

Response:  
`202` Accepted for processing  

Errors:  
- `403` missing required share permission
- `404` share or file not found / unavailable on this storage node
- `409` version conflict / file not synchronized
- `428` missing If-Match
- `400` malformed If-Match
- `500` local storage write/delete failed

#### /s/{link_hash}/files/{file_id}/preview endpoint
##### GET /s/{link_hash}/files/{file_id}/preview
Streams the best browser-viewable representation of the file selected by the storage node for public anonymous read access.

Example:
```http request
GET /s/JDFpfRV6Sis2rNuwYvaLa07F-CJE4rqbEGMwbY4RBb8/files/207/preview
X-API-Version: 1
```

Behavior:
- Requires anonymous read permission.
- The storage node decides which representation is appropriate for preview based on file type and effective sharing configuration.
- The preview may be the unchanged original file when the original format is already suitable for browser viewing.
- The preview may be a generated derivative, for example a progressive JPEG generated from an original JPEG.
- Preview handling is centralized in the storage node so clients do not need file-type-specific preview selection logic.
- Preview content is streamed from the storage node that owns the share replica.
- Preview content is not proxied through the coordinator.
- Preview content is not fetched from other storage nodes in v1.
- The request identifies files by numeric file_id; raw filesystem paths are not accepted.
- link_hash must match an active public share.
- Share must be active, not expired, and available on this storage node.
- Replica must be active.
- File must belong to this share inventory.
- File must be active.
- Local replica file must be synchronized.
- If the file is known but not synchronized locally, preview access returns 409.
- Content-Type describes the representation returned by the preview endpoint.
- Content-Disposition is `inline` and contains the original file name when applicable.
- ETag identifies the source file version and preview representation.
- Range requests may be supported when the selected preview representation can be served using byte ranges.

Example response for a generated JPEG preview:
```
200 OK
Content-Type: image/jpeg
ETag: "file-207-v4-preview"
Cache-Control: private, max-age=0, must-revalidate
Content-Disposition: inline; filename="photo.jpg"
```

Errors:
- `400` malformed Range header
- `403` matching public share exists but anonymous read is not allowed
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` file not synchronized
- `415` preview unsupported for this file type
- `416` requested range not satisfiable
- `500` preview generation or local storage read failed

#### /s/{link_hash}/files/{file_id}/thumbnail endpoint
##### GET /s/{link_hash}/files/{file_id}/thumbnail
Streams thumbnail content from the server.

Query parameters:
- `size` optional
  - if omitted, the configured default thumbnail size is used
  - if provided, the value must match one of the configured allowed thumbnail sizes

Example:
`GET /shares/17/files/125/thumbnail?size=256`

Behavior:
- Thumbnail response format is `image/jpeg` for generated thumbnail or `image/svg+xml` for generic thumbnail.
- Files exceeding automatic generation limits receive a generic SVG thumbnail.
- Thumbnail size must be one of the configured allowed thumbnail sizes.
- If `size` is omitted, the configured default thumbnail size is used.

Response:
```
200 OK
Content-Type: image/jpeg
Cache-Control: public, max-age=31536000, immutable
ETag: "file-125-v4-s256"
```

Errors:
- `400` invalid thumbnail size requested
- `404` share or file not found / unavailable / inactive / expired on this storage node
- `409` file not synchronized
- `415` thumbnail generation unsupported for this file type
- `503` coordinator unavailable for uncached token validation or storage node temporarily lacks memory for thumbnail generation
- `500` thumbnail generation or local cache error

## Coordinator Node Control API
This API is exposed on the coordinator and used by the storage nodes to get data from the coordinator.

Base path for the endpoints in this section is `/node/`.

### /auth endpoint

Node authentication model:
- node `access_token` is a signed JWT with `token_type = "node"`
- node `refresh_token` is an opaque random token
- node refresh tokens are stored server-side only as a hash
- node refresh tokens are rotated on successful refresh
- `transfer_token_public_key` is the coordinator transfer-token verification public key
- `node_id` and `secret` are used only to obtain a node token pair
- `public_key` is transferred from node to the coordinator for later data encryption from the coordinator 
- the node secret is stored hashed in the coordinator database and kept as plaintext only in node configuration
- transfer token private key is never returned to storage nodes
- node authentication does not update node address
- node authentication does not update node online/offline status
- node runtime reporting will be handled later by separate internal endpoints

Node auth config:
- `app.coordinator_url`
  - coordinator base URL used by storage nodes when authenticating with the coordinator
- `app.api_request_timeout`
  - timeout for coordinator control-plane API requests; defaults to `15s`
- `app.file_transfer_timeout`
  - timeout for replica file-content transfers; defaults to `30m`
- `auth.node_secret`
  - plaintext node secret configured on the node side and verified against the hashed secret stored in the coordinator database

#### POST /auth/login
Authenticates a node and returns a new node token pair.

Behavior:
- validates `node_id` and `secret`
- verifies the provided node secret against the hashed secret stored in the coordinator database
- returns a signed JWT node access token with `token_type = "node"`
- returns a new opaque node refresh token
- returns `transfer_token_public_key`, which storage nodes keep in volatile memory and use to verify coordinator-issued file transfer tokens
- creates or replaces the node refresh-token session on the server
- stores `public_key` in `nodes.public_key`
- does not update node address
- does not update node online/offline status

Request body:
- `node_id` required
- `secret` required
- `public_key` required, storage node public key PEM
- `version` optional, node version
- `commit` optional, node commit hash
- `build` optional, build date

Example request:
```json
{
  "node_id": "node-a",
  "secret": "plaintext-node-secret-from-node-config",
  "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n",
  "version": "1.0.0",
  "commit": "7dc762c",
  "build": "2026-07-20T17:20:19Z"
}
```

Example response:
```json
{
  "node_id": "node-a",
  "access_token": "node-access-token-value",
  "refresh_token": "node-refresh-token-value",
  "access_token_expires_at": "2026-05-20T12:30:00Z",
  "refresh_token_expires_at": "2026-05-20T20:30:00Z",
  "transfer_token_public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n"
}
```

Possible errors:
- `400` invalid JSON payload
- `401` invalid node credentials
- `403` disabled node
- `403` revoked node

#### POST /auth/refresh
Exchanges a node refresh token for a new node token pair.
The refresh token is rotated on success, so the old refresh token becomes invalid.

Behavior:
- hashes the provided refresh token and looks up the matching server-side node session
- rejects invalid, expired, revoked, disabled, or revoked-node sessions
- revokes the old node refresh-token session
- returns a new signed JWT node access token with `token_type = "node"`
- returns a new opaque node refresh token
- returns the current `transfer_token_public_key`
- does not update node address
- does not update node online/offline status

Request body:
- `refresh_token` required

Example request:

```json
{
  "refresh_token": "node-refresh-token-value"
}
```

Example response:

```json
{
  "node_id": "node-a",
  "access_token": "new-node-access-token-value",
  "refresh_token": "new-node-refresh-token-value",
  "access_token_expires_at": "2026-05-20T13:00:00Z",
  "refresh_token_expires_at": "2026-05-20T21:00:00Z",
  "transfer_token_public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n"
}
```

Possible errors:
- `400` invalid JSON payload
- `401` invalid token
- `401` expired token
- `401` revoked token
- `403` disabled node
- `403` revoked node

#### GET /auth/me
Returns the currently authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the coordinator database
- returns node identity and current status only
- does not update node address
- does not update node online/offline status

Example request:

```http
GET /node/auth/me
Authorization: Bearer node-access-token-value
X-API-Version: 1
```

Example response:

```json
{
  "id": "node-a",
  "status": "offline"
}
```

Possible errors:
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node

### /users/auth endpoint
Coordinator-only internal endpoints used by storage nodes to authenticate normal users on behalf of the storage-node
sharing API and sharing UI in storage-only mode.

Authorization:
- requires `Authorization: Bearer <node-access-token>`
- any valid node access token identifies the caller as a storage node for internal API purposes

Common behavior:
- the node access token is validated before the user request is processed; a rejected node token returns `401` with
  detail `missing authenticated node`, which storage nodes use to re-authenticate and retry once
- user auth failures use the same errors as the coordinator Admin API `/auth` endpoints and are not retried
- `source_address` is the client address observed by the storage node; it is optional and stored as
  `user_logs.source_address`
- `user_logs.node_id` is the node identified by the node access token; it cannot be set in the request body
- unknown request body fields are rejected with `422`

#### POST /users/auth/login
Authenticates a user. Same behavior and response as coordinator Admin API `POST /api/admin/auth/login`.

Request body:
```json
{
  "username": "marko",
  "password": "secret",
  "source_address": "203.0.113.5"
}
```

Possible errors:
- `401` missing authenticated node
- `401` invalid username or password
- `403` disabled or revoked node
- `403` inactive user

#### POST /users/auth/refresh
Refreshes a user token pair. Same behavior and response as coordinator Admin API `POST /api/admin/auth/refresh`.

Request body:
```json
{
  "refresh_token": "user-refresh-token",
  "source_address": "203.0.113.5"
}
```

Possible errors:
- `401` missing authenticated node
- `401` invalid or expired token
- `403` disabled or revoked node
- `403` inactive user

#### POST /users/auth/logout
Revokes the session of the provided user access token. Same behavior as coordinator Admin API
`POST /api/admin/auth/logout`, but the user access token is sent in the body because `Authorization` carries the node
token.

Request body:
```json
{
  "access_token": "user-access-token",
  "source_address": "203.0.113.5"
}
```

Response: `204 No Content`

Possible errors:
- `401` missing authenticated node
- `401` invalid token
- `403` disabled or revoked node

#### POST /users/auth/validate
Introspects a normal user access token for the storage-node sharing API.

Behavior:
- parses and validates the provided normal user access token using coordinator auth logic
- verifies JWT signature and expiration
- rejects node tokens
- rejects invalid or expired tokens with `401`
- rejects deleted or inactive users with `403`
- does not require refresh-token/session lookup in v1 beyond existing access-token validation
- does not expose password, roles or global permissions
- is not written to `user_logs`

Request body:
```json
{
  "access_token": "normal-user-access-token"
}
```

Example response:
```json
{
  "user_id": 15,
  "username": "marko",
  "name": "Marko",
  "status": "active",
  "access_token_expires_at": "2026-04-07T12:30:00Z"
}
```

Possible errors:
- `401` missing authenticated node
- `401` invalid, expired or non-user access token
- `403` disabled or revoked node
- `403` deleted or inactive user

### /nodes endpoint

This endpoint is node-authenticated and does not require any explicit permission beyond a valid node access token.

#### POST /nodes
Reports node availability to the coordinator.

Behavior:
- validates the bearer node JWT
- resolves the current node ID from the auth token
- updates `nodes.address` from the request body
- updates `nodes.interval` from the heartbeat interval in seconds
- updates `nodes.last_seen` to the current coordinator time
- updates node status according to current WebSocket connectivity and heartbeat freshness
- ensures each active replica assigned to the node with pending `replica_files` has a pending `reconcile_replica`
  command for that destination replica
- returns pending durable coordinator commands for that node
- returns `logs.last_id`, the highest node log id the coordinator has processed for that node (`0` when nothing was
  uploaded); storage nodes use it to continue log ids after a restart and to detect lost uploads
- does not delete or mutate commands as part of delivery
- acts as fallback command delivery when the websocket command channel is unavailable

Request body:
- `address` required
- `interval` required, greater than zero, heartbeat interval in seconds

Example request:

```json
{
  "address": "https://node-address:8081",
  "interval": 600
}
```

Example response:

```json
{
  "node_id": "node-a",
  "address": "https://node-address:8081",
  "last_seen": "2026-05-21T12:00:00Z",
  "commands": [
    {
      "id": 7,
      "node_id": "node-a",
      "type": "refresh_state",
      "status": "pending",
      "payload": {},
      "created_at": "2026-05-21T11:59:00Z",
      "updated_at": "2026-05-21T11:59:00Z"
    }
  ],
  "logs": {
    "last_id": 1234
  }
}
```

Possible errors:
- `400` invalid JSON payload
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node
- `500` failed to schedule replica synchronization; error detail identifies the destination replica, node, inventory,
  and configured upstream replica

#### GET /nodes/ws
Establishes the node websocket command channel.

Behavior:
- validates the bearer node JWT from the websocket handshake request
- upgrades the connection to websocket
- keeps the connection open for coordinator-to-node command delivery
- marks the node `online` while at least one WebSocket connection is active
- reconciles node status from heartbeat freshness when the last WebSocket connection closes
- sends messages in the `NodeCommand` format
- does not replace heartbeat reporting; `POST /node/nodes` is still required for node availability updates

Handshake headers:
- `Authorization: Bearer <node-access-token>`
- `X-API-Version: 1`

Example request:

```http
GET /node/nodes/ws
Authorization: Bearer node-access-token-value
X-API-Version: 1
Upgrade: websocket
Connection: Upgrade
```

Example message:

```json
{
  "id": 7,
  "node_id": "node-a",
  "type": "refresh_state",
  "status": "pending",
  "payload": {},
  "created_at": "2026-05-21T11:59:00Z",
  "updated_at": "2026-05-21T11:59:00Z"
}
```

A `refresh_state` payload of `{}` requests a full node refresh; `{"replica_id": 4}` scopes it to one replica. See
[refresh_state](application.md#refresh_state).

Possible errors:
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node
- `426` upgrade required

### /nodes/logs endpoint

#### POST /nodes/logs
Uploads a batch of storage-node log lines.

Authorization:
- requires `Authorization: Bearer <node-access-token>`

Request:
- `Content-Type: application/x-ndjson`
- `Content-Encoding: gzip` (an uncompressed body is also accepted)
- the body is JSON lines, one log entry per line, at most 5000 lines and 10 MB decompressed
- every line has a node-assigned `id`, unique per node across all log types, and a `type`
- `node_id` is taken from the node access token; a `node_id` in a line is ignored

Line types:
- `share_access`, stored in `share_access_logs`; fields: `id`, `type`, `timestamp`, `action` (`list`, `read`,
  `upload`, `update`, `delete`), `success`, `message`, `share_id`, `file_id`, `path`, `user_id`, `anonymous`,
  `source` (`http`, `fuse`), `bytes`, `source_address`

Example line:
```json
{"id":1234,"type":"share_access","timestamp":"2026-11-11T21:44:49Z","action":"read","success":true,"share_id":4,"file_id":41,"path":"docs/a.pdf","anonymous":true,"source":"http","bytes":52311,"source_address":"203.0.113.5"}
```

Behavior:
- valid lines are stored in one transaction
- invalid lines (unreadable JSON, missing id or timestamp, unknown type, invalid field values) and lines whose
  `(node_id, id)` is already stored are rejected individually and listed in `rejected`; the other lines are stored
- the node log cursor advances to the highest id in the batch, including rejected lines, so the node does not send
  them again
- `last_id` in the response is the cursor after the upload

Example response:
```json
{
  "last_id": 1234,
  "rejected": [
    {"id": 1230, "line": 3, "error": "invalid action \"preview\""}
  ]
}
```

Possible errors:
- `400` invalid log body (for example invalid gzip data)
- `401` missing authenticated node
- `403` disabled or revoked node
- `413` log batch too large
- `415` unsupported content encoding

### /commands endpoint

This endpoint is node-authenticated and does not require any explicit permission beyond a valid node access token.

#### PATCH /commands/{command_id}
Updates the status of a durable coordinator command for the authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- loads the command from coordinator storage
- rejects attempts to update commands owned by another node
- validates the requested command status
- updates command status and `updated_at`
- stores `last_error` when `error` is provided

Example request:

```json
{
  "status": "failed",
  "error": "refresh failed"
}
```

Request body:
- `status` required, one of `pending`, `completed`, `failed`, `canceled`
- `error` optional, stored as `last_error`

Example response:

```json
{
  "id": 7,
  "node_id": "node-a",
  "type": "refresh_state",
  "status": "failed",
  "payload": {},
  "created_at": "2026-05-21T11:59:00Z",
  "updated_at": "2026-05-21T12:05:00Z",
  "last_error": "refresh failed"
}
```

Possible errors:
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node
- `403` node command belongs to another node
- `400` invalid node command status
- `404` node command not found

### /replicas endpoint

This endpoint is node-authenticated and returns replicas assigned to the authenticated node only.

#### GET /replicas
Returns the current replica assignments for the authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- returns only replicas whose `node_id` matches the authenticated node
- may include deleted replicas so storage nodes can stop runtime work for them
- does not support user-style filtering or pagination

Example response:
```json
[
  {
    "id": 1,
    "inventory_id": 1,
    "inventory_type": "folder",
    "node_id": "node-a",
    "uri": "/data/photos",
    "status": "active",
    "type": "filesystem",
    "upstream_replica_id": null,
    "storage_profile": "",
    "follow_symlinks": false
  }
]
```

Possible errors:
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node

### /shares endpoint

This endpoint is node-authenticated and returns shares assigned to replicas on the authenticated node only.

#### GET /shares
Returns the current share assignments for the authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- returns only shares whose replica `node_id` matches the authenticated node
- includes per-user and anonymous share permissions
- includes the share `properties` object; unset property fields are returned as `null`
- `properties.fuse_enabled` tells the storage node whether to expose the share as a read-only FUSE mount
- includes `file_ids`, the inventory file IDs of a subset share; an empty list means the whole replica is shared
- does not support user-style filtering or pagination

Example request:

```http
GET /node/shares
Authorization: Bearer node-access-token-value
X-API-Version: 1
```

Example response:

```json
[
  {
    "id": 1,
    "inventory_id": 1,
    "replica_id": 3,
    "name": "Vacation March 2026",
    "status": "active",
    "link_hash": "ImyZbX8zv0UrsCB7Rthq9R7nQMMKRyhT",
    "share_expiration": "2026-03-17T10:30:00Z",
    "properties": {
      "view": "grid",
      "page_size": 100,
      "thumbnail_size": 256,
      "theme": "dark",
      "sort": "taken",
      "order": "desc",
      "fuse_enabled": true
    },
    "file_count": 2,
    "file_ids": [10, 11],
    "user_permissions": [
      {
        "user_id": 15,
        "permissions": ["read", "create", "update", "delete"]
      },
      {
        "user_id": 16,
        "permissions": ["read"]
      }
    ],
    "anonymous_permissions": ["read"]
  }
]
```
Behavior: 
`user_permissions` returned here are effective permissions for all the users derived from user roles and per-use permissions.  

Possible errors:
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node

### /replicas/{id}/files endpoint

This endpoint is node-authenticated and does not require any explicit permission beyond a valid node access token.

#### GET /replica/{id}/files
Returns the complete file state for a replica owned by the authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- verifies the replica belongs to the authenticated node
- returns an unpaginated `files` list intended for storage-node volatile state hydration
- filters by `replica_files.status` when the optional `status` query parameter is provided
- joins `replica_files` with `inventory_files`
- includes file metadata from `inventory_files`
- includes replica-local `status` and `version` from `replica_files`

The response deliberately uses separate `inventory_*` and `replica_*` fields because inventory file version/status and replica file version/status can differ.

Query parameters:
- `status` optional, one of `changed`, `pending`, `synchronized`, `conflict`, `error`

Example request:

```http
GET /node/replica/7/files?status=pending
Authorization: Bearer node-access-token-value
X-API-Version: 1
```

Example response:

```json
{
  "files": [
    {
      "file_id": 10,
      "replica_id": 7,
      "inventory_id": 3,
      "relative_uri": "album/img.jpg",
      "size": 200,
      "hash": "inventory-hash",
      "inventory_status": "active",
      "inventory_version": 5,
      "replica_status": "pending",
      "replica_version": 4,
      "created": "2026-05-21T11:00:00Z",
      "modified": "2026-05-21T12:00:00Z",
      "metadata": {
        "duration_ms": "12500"
      }
    }
  ]
}
```

`metadata` contains file-type specific viewer metadata by canonical key and is omitted for files without metadata. It
is used by the storage-node share viewer for sorting and display and never by replication.

Possible errors:
- `400` invalid replica file status
- `401` missing authenticated node
- `403` disabled node
- `403` revoked node
- `403` replica does not belong to authenticated node
- `404` replica not found

#### POST /replica/{id}/files
Reports one or more file states detected on a specific replica.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- verifies the replica belongs to the authenticated node
- supports explicit `action` values: `created`, `updated`, `deleted`
- preserves backward compatibility when `action` is omitted:
  - if `file_id` is provided, treats the entry as an update for an existing `inventory_files` row
  - if `file_id` is omitted, creates a new `inventory_files` row unless a deleted row with the same `relative_uri` can be restored
- restores a deleted `inventory_files` row to `active` when the reported `file_id` and `relative_uri` match it
- restores a deleted `inventory_files` row to `active` when a new-file report omits `file_id` but matches its `relative_uri`
- updates `inventory_files` metadata and increments file version for existing/restored files
- creates new `inventory_files` rows at version `1`
- inserts a journal row for each changed file using the previous version and `updated` action, `restored` action for deleted-to-active files, or version `0` and `created` action for newly created files
- updates the reporting replica row in `replica_files` to the new version and `synchronized`
- marks the same file on other existing replicas as `pending`
- for `action = "deleted"`, sets `inventory_files.status` to `deleted`, increments `inventory_files.version`, inserts a `deleted` journal action with the previous version, marks the reporting replica file `synchronized`, marks other replicas `pending`, and creates reconciliation commands using existing source-selection logic
- if `action = "deleted"` is repeated for an already deleted inventory file, treats it as already synchronized and does not increment version or insert another journal row
- ignores content-changing reports for existing inventory files when the reporting replica is not synchronized to the current inventory version for that file
- ignores timestamp-only reports: content identity is `relative_uri` + `file_size` + `file_hash`
- requires storage backends to report `file_hash` as a BLAKE3 content hash; provider fingerprints such as S3 ETag are not file hashes
- if a reported `created` or `updated` entry has the same content identity as the authoritative active `inventory_files` row, it does not increment version, insert journal rows, mark other replicas pending, or create reconciliation commands
- if a matching no-content-change report comes from a pending replica, that replica file may be marked `synchronized` at the authoritative inventory version
- rejects a provided `file_id` that belongs to a different inventory
- rejects a provided `file_id` when its current `relative_uri` differs from the reported `relative_uri`
- for base replicas, rejects a new-file report when another active file in the same inventory already has the same `relative_uri`
- for downstream replicas whose `upstream_replica_id` is not null, does not update `inventory_files`, increment versions, or create file journal entries
- for downstream reports affecting known active inventory files, marks only the reporting `replica_files` rows `pending` and creates a `reconcile_replica` command sourced from the configured upstream
- for downstream reports affecting unknown paths or paths matching deleted inventory files, includes those paths in the `reconcile_replica` command for deletion from the downstream replica
- rejects invalid or inconsistent explicit actions
- for a `created` entry with `share_id`, adds the resulting active file to that share, also when the file was already
  reported with the same content; the share must be active, belong to the reporting replica and already have share
  files, and the replica must be a base replica
- validates `metadata` entries and silently drops invalid ones: unknown keys, a `value_type` different from the key's
  type, values not in canonical format, empty `source`; only the first entry per key and at most 32 entries are kept
- when a report creates a new file version (created, updated, restored), replaces all `file_metadata` rows of the
  file with the reported entries at the new version; a report without `metadata` removes the old metadata
- when a `created` or `updated` entry has the same content identity as the authoritative file, stores its `metadata`
  only if the file has no metadata yet, without changing the version
- ignores `metadata` of `deleted` entries, of non-authoritative reports and of downstream replica reports

Request body:
- `files` required
- each file entry contains:
  - `action` optional; allowed values are `created`, `updated`, `deleted`
  - `file_id` optional; omitted means a new file unless a deleted file with the same `relative_uri` is restored
  - `relative_uri`
  - `file_size` required for `created` and `updated`, omitted for `deleted`
  - `file_hash` required for `created` and `updated`, omitted for `deleted`
  - `created_time` required for `created` and `updated`, omitted for `deleted`
  - `modified_time` required for `created` and `updated`, omitted for `deleted`
  - `share_id` optional, only for `created`; used by subset share uploads
  - `metadata` optional, only meaningful for `created` and `updated`; list of file-type specific viewer metadata
    entries `{ "source", "key", "value_type", "value" }` extracted while the file hash was calculated
    (see [file metadata](application.md#file-metadata))

Validation rules:
- `action = "created"` requires omitted `file_id` and requires `relative_uri`, `file_size`, `file_hash`, `created_time`, and `modified_time`
- `action = "updated"` requires `file_id`, `relative_uri`, `file_size`, `file_hash`, `created_time`, and `modified_time`
- `action = "deleted"` requires `file_id` and `relative_uri`; `file_size`, `file_hash`, `created_time`, and `modified_time` must be omitted
- unknown `action` values return `400 invalid file action`
- timestamp-only changes must not be reported as `updated`

Example created request:

```json
{
  "files": [
    {
      "action": "created",
      "relative_uri": "photos/image026.jpg",
      "file_size": 200,
      "file_hash": "new-hash",
      "created_time": "2026-05-21T12:00:00Z",
      "modified_time": "2026-05-21T12:00:00Z"
    }
  ]
}
```

Example created request with metadata:

```json
{
  "files": [
    {
      "action": "created",
      "relative_uri": "photos/image027.jpg",
      "file_size": 200,
      "file_hash": "new-hash",
      "created_time": "2026-05-21T12:00:00Z",
      "modified_time": "2026-05-21T12:00:00Z",
      "metadata": [
        { "source": "exif", "key": "capture_time", "value_type": "time", "value": "2026-05-20T17:03:12" },
        { "source": "exif", "key": "capture_offset", "value_type": "text", "value": "+02:00" },
        { "source": "image", "key": "width", "value_type": "int", "value": "4032" },
        { "source": "image", "key": "height", "value_type": "int", "value": "3024" }
      ]
    }
  ]
}
```

Example updated request:

```json
{
  "files": [
    {
      "action": "updated",
      "file_id": 10,
      "relative_uri": "photos/image025.jpg",
      "file_size": 200,
      "file_hash": "new-hash",
      "created_time": "2026-05-21T12:00:00Z",
      "modified_time": "2026-05-21T12:00:00Z"
    }
  ]
}
```

Example deleted request:

```json
{
  "files": [
    {
      "action": "deleted",
      "file_id": 10,
      "relative_uri": "photos/image025.jpg"
    }
  ]
}
```

Successful response:
- `204 No Content`

Possible errors:
- `400` invalid JSON payload
- `400` invalid file action
- `401` missing authenticated node
- `403` disabled or revoked node
- `403` replica does not belong to authenticated node
- `400` invalid replica file update
- `404` replica not found
- `404` inventory file not found

#### PATCH /replica/{id}/files/{file_id}
Updates local status for one file on a replica owned by the authenticated storage node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- verifies the replica belongs to the authenticated node
- validates `status` against `ReplicaFileStatus` values: `changed`, `pending`, `synchronized`, `conflict`, `error`
- updates `replica_files.status` for `(replica_id, file_id)`
- when `status = "synchronized"`, requires `version` and verifies it matches `inventory_files.version`
- when `status = "synchronized"`, updates `replica_files.version` to the verified version
- if `error` is provided, logs the message on the coordinator for now
- does not update `inventory_files`
- does not create file journal entries
- does not persist the error message yet

Request body:
- `status` required
- `version` required only when `status = "synchronized"`
- `error` optional

Example request:

```json
{
  "status": "synchronized",
  "version": 5
}
```

Successful response:
- `204 No Content`

Possible errors:
- `400` invalid JSON payload
- `400` invalid replica file status
- `400` invalid replica file update
- `409` synchronized version no longer matches the current inventory version
- `401` missing authenticated node
- `403` disabled or revoked node
- `403` replica does not belong to authenticated node
- `404` replica not found
- `404` replica file not found

### /config endpoint
#### GET /config
Returns list with all known user-changeable configuration values as key-value pairs.

Example response:
```json
[
  {
    "key": "sharing.thumbnail_sizes",
    "value": [128, 256, 512]
  },
  {
    "key": "sharing.thumbnail_default_size",
    "value": 256
  },
  {
    "key": "sharing.thumbnails_generate_for_video",
    "value": true
  },
  {
    "key": "sharing.video_inline_max_size_mb",
    "value": 25
  },
  {
    "key": "sharing.video_playback_enabled",
    "value": true
  },
  {
    "key": "sharing.enabled",
    "value": true
  }
]
```

Possible errors:
- `401` missing authenticated node
- `403` disabled or revoked node

### /config/storage-profiles endpoint
This endpoint is node-authenticated and returns storage profiles referenced by replicas assigned to the authenticated node.

#### GET /config/storage-profiles
Returns storage connection profiles required by replicas assigned to the authenticated node.

Behavior:
- validates the bearer node JWT
- resolves the current node from the auth token
- loads all replicas assigned to the authenticated node
- collects all distinct non-empty `storage_profile` values referenced by those replicas
- returns referenced S3 and SFTP profiles; local profiles override coordinator profiles with the same name
- returns each storage profile at most once
- returns the storage profile name in plaintext
- encrypts the complete storage profile separately for the authenticated node
- uses the node public key (`nodes.public_key` value) saved on node login
- fails if the authenticated node has no public key
- encrypts each storage profile independently
- returns an empty array when the node has no replicas requiring storage profiles
- does not return unused storage profiles
- storage profile names are unique
- storage profile ordering is implementation-defined

Encryption:
- each storage profile is encrypted specifically for the authenticated node
- coordinator uses the node public key associated with the authenticated node
- storage node decrypts the payload using its corresponding private key
- storage profiles are encrypted using envelope encryption
- storage profile plaintext is encrypted with a randomly generated symmetric key using authenticated encryption
- the symmetric key is encrypted with the node RSA public key using RSA-OAEP with SHA-256
- the encrypted payload contains all data required to reconstruct the storage profile after decryption
- encrypted profile data is opaque to API callers and must not be modified

Example request:
```http request
GET /node/config/storage-profiles
Authorization: Bearer node-access-token-value
X-API-Version: 1
```
Example response:
```json
[
  {
    "name": "backblaze",
    "encrypted_key": "lA7Y5EG4/qfxePh...OpEKjr",
    "nonce": "WaDLPNB2aGp/ul/9",
    "payload": "wAQv4Hay...lUoK1E="
  },
  {
    "name": "aws",
    "encrypted_key": "...",
    "nonce": "erNgvSKjWtb9dR8",
    "payload": "..."
  }
]
```

Values:
- `name`: profile name
- `encrypted_key`: base64 rsa oaep sha256 encrypted symmetric key
- `nonce`: base64 aes gcm nonce
- `payload`: base64 aes gcm ciphertext

The decrypted plaintext represented by payload contains the complete storage profile required by the storage driver, 
for example:
```json
{
  "endpoint": "https://s3.eu-central-003.backblazeb2.com",
  "region": "eu-central-003",
  "access_key_id": "...",
  "secret_access_key": "..."
}
```
Every decrypted profile must explicitly specify `type` as `s3` or `sftp`; missing or unsupported types are rejected.
SFTP payloads include `type`, `username`, `private_key_file`, and `known_hosts_file`; file contents are never transferred.
Storage drivers must ignore unknown fields to allow future extensibility.

Possible errors:
- `401` missing authenticated node
- `403` disabled or revoked node
- `409` node encryption public key not registered
- `500` failed to encrypt storage profile

## Storage Transfer API
This API is exposed on the storage nodes and used for ndoe-to-node file transfer.

Base path for the endpoints in this section is `/transfer/`.  

Endpoints use transfer token issued by the coordinator and signed by coordinator private key.
Node can decrypt transfer token using coordinator public kay received on [node login](#post-authlogin-2).

### /replicas/{replica_id}/files/{file_id}/content endpoint
#### GET /replicas/{replica_id}/files/{file_id}/content endpoint
Streams replica file content from a source storage node to a target storage node.

Example request:
```http request
GET /replicas/{replica_id}/files/{file_id}/content?version=123
Authorization: Bearer node-access-token-value
X-API-Version: 1
```

Behavior:
- requires `Authorization: Bearer <transfer-token>`
- verifies the transfer token with the `transfer_token_public_key` stored in storage-node volatile runtime state
- verifies JWT signature and time claims (`iat`, `nbf`, `exp`)
- verifies token `purpose = "replica_file_transfer"`
- verifies token audience matches the source node id
- verifies token subject identifies the destination node
- verifies token `source_replica_id` matches the request path
- verifies this node owns the requested source replica using local volatile replica state
- verifies local replica file state matches the requested file/version when that state is available
- resolves `relative_uri` under the replica URI using the source replica storage backend and rejects path traversal
- streams the file without loading the full file into memory

The `version` query parameter is an authorization and integrity check. Historical versions are not stored or served; the endpoint only serves the current local file if local state matches the requested version.

Transfer tokens are coordinator-issued, short-lived, and scoped to a source replica, destination replica, source node, and destination node. A single token can authorize multiple file downloads during one `reconcile_replica` operation. Tokens are intentionally not file-specific yet; file/version validation is handled through coordinator state and `replica_files`.

Expected transfer token claims:

```json
{
  "purpose": "replica_file_transfer",
  "source_replica_id": 1,
  "destination_replica_id": 2,
  "source_node_id": "source-node-id",
  "destination_node_id": "target-node-id",
  "iss": "coordinator",
  "aud": "source-node-id",
  "sub": "target-node-id",
  "iat": 1234567890,
  "nbf": 1234567890,
  "exp": 1234568790
}
```

Example request:

```http
GET /replicas/1/files/10/content?version=123
Authorization: Bearer transfer-token-value
```

Successful response:
- `200 OK`
- body is raw file content
- `Content-Length` is set when local file size is available

Possible errors:
- `401` missing, invalid, expired, or unverifiable transfer token
- `403` token is valid but not authorized for the requested source replica
- `404` local replica or file does not exist
- `409` local replica file state does not match the requested version
