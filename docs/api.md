# HMiMG Backend API Documentation

Base URL: `/api`

All endpoints except Login/Register/Public Settings require the `Authorization` header with a valid JWT token.
Header format: `Authorization: Bearer <token>`

Common error response:
```json
{ "error": "..." }
```

## Installer

The web installer endpoints are only available before installation completes; afterwards they return `404`. While not installed, all other `/api/*` endpoints return `503`. Full paths (under the `/api` base URL): `/api/install/status`, `/api/install/database`, `/api/install/admin`, `/api/install/site`.

### Get Install Status
- **URL**: `/install/status`
- **Method**: `GET`
- **Response**:
  ```json
  {
    "installed": false,
    "has_db": false,
    "db_error": "",
    "step": "",
    "version": "1.0.0",
    "upload_writable": true
  }
  ```
- **Notes**: `step` is the install progress: `""` (no database) → `database` (tables created) → `admin` (admin created) → `done`.

### Configure Database
- **URL**: `/install/database`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "driver": "mysql",  // or "postgres"
    "host": "127.0.0.1",
    "port": 3306,
    "user": "hmimg",
    "password": "...",
    "name": "hmimg_db",
    "test_only": false  // true = only test the connection
  }
  ```
- **Notes**: On success (non-test), the connection is written back to `.env`, tables are created via AutoMigrate, and the DB handle becomes active in-process (no restart needed).

### Create Admin Account
- **URL**: `/install/admin`
- **Method**: `POST`
- **Body**:
  ```json
  { "username": "admin", "password": ">=8chars", "email": "", "phone": "" }
  ```
- **Notes**: Requires `step=database`. No default admin/admin anymore.

### Site Settings & Lock Installer
- **URL**: `/install/site`
- **Method**: `POST`
- **Body**:
  ```json
  { "website_title": "HMiMG", "default_language": "zh", "max_users": 100, "allow_registration": false }
  ```
- **Notes**: Requires `step=admin`. Writes `installed=true` which locks the installer permanently.

## Authentication

### Login
- **URL**: `/login`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "username": "admin",
    "password": "password"
  }
  ```
- **Response**:
  ```json
  {
    "token": "jwt_token_string",
    "user": { "id": 1, "username": "admin", "role": "admin" }
  }
  ```

### Register
- **URL**: `/register`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "username": "user",
    "password": "password",
    "email": "user@example.com",
    "phone": "1234567890"
  }
  ```
- **Response**:
  ```json
  { "message": "Registered successfully" }
  ```

### Update Admin Profile
- **URL**: `/admin/update`
- **Method**: `PUT`
- **Headers**: `Authorization: Bearer <token>`
- **Body** (optional fields):
  ```json
  {
    "username": "newadmin",
    "email": "new@example.com",
    "phone": "+1234567890",
    "oldPassword": "currentPassword",
    "password": "newPassword"
  }
  ```
- **Response**:
  ```json
  { "message": "Profile updated successfully", "passwordChanged": true }
  ```

---

## Public Settings (No Auth)

### Get Public Settings
- **URL**: `/settings/public`
- **Method**: `GET`
- **Response**:
  ```json
  {
    "allow_registration": true,
    "website_title": "HMiMG",
    "default_language": "zh"
  }
  ```

## Albums

Album objects include a `visibility` field (default `private`) and a `can_upload` field (whether the current user may upload to the album). `visibility` defines the access level other logged-in users have to the album:

| `visibility` | Description | Others can upload | Others can view images |
|---|---|---|---|
| `shared` | Shared album | Yes | All images |
| `dropbox` | Public-private album | Only individually authorized users | Only their own uploads; unauthorized users cannot see the album |
| `private` | Fully private album | No | Not visible (the album itself is hidden too) |

The album creator and administrators always have full access. No level lets other users modify or delete the album itself. Image edit/delete rights are independent of album visibility: only the uploader, the album creator and administrators may change an image.

For `dropbox` albums, administrators grant upload access to regular users one by one (see [Album Grants](#album-grants-admin-only)). A user without a grant cannot see the album or upload to it; revoking a grant takes effect immediately.

### Get All Albums
- **URL**: `/albums`
- **Method**: `GET`
- **Response**: Array of album objects. Administrators receive every album; regular users receive the albums they created plus shared albums and public-private albums they are authorized for.

### Get Single Album
- **URL**: `/albums/:id`
- **Method**: `GET`
- **Response**: Album object.

### Create Album
- **URL**: `/albums`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "name": "My Trip",
    "description": "Photos from 2024"
  }
  ```
- **Response**:
  ```json
  { "id": 1, "name": "My Trip", "description": "..." }
  ```

### Update Album
- **URL**: `/albums/:id`
- **Method**: `PUT`
- **Body** (all fields optional; omitted fields keep their current value):
  ```json
  {
    "name": "Updated Name",
    "description": "Updated Description",
    "visibility": "shared"
  }
  ```
- **Permissions**: The creator and administrators may change the name and description. `visibility` (`shared` / `dropbox` / `private`; invalid values return 400) can only be changed by administrators; other users receive 403.
- **Response**:
  ```json
  { "message": "Album updated", "id": "1" }
  ```

### Album Grants (admin only)
Grants give individual regular users upload access to a `dropbox` album. All three endpoints return 403 for non-administrators and 400 when the album is not a `dropbox` album.

- **List grants** — `GET /albums/:id/grants` → `[ { "user_id": 2, "username": "alice", "created_at": "..." } ]`
- **Grant access** — `POST /albums/:id/grants` with `{ "user_id": 2 }` → `{ "user_id": 2, "username": "alice" }`. Returns 404 if the user does not exist, 400 for administrators or the album owner (they already have full access). Granting twice is idempotent.
- **Revoke access** — `DELETE /albums/:id/grants/:userId` → `{ "ok": true }`

Grants are removed automatically when the album or the user is deleted.

### Delete Album
- **URL**: `/albums/:id`
- **Method**: `DELETE`
- **Response**:
  ```json
  { "message": "Album deleted" }
  ```

---

## Collections

### Get All Collections
- **URL**: `/collections`
- **Method**: `GET`
- **Response**: Array of collection objects.

### Get Single Collection
- **URL**: `/collections/:id`
- **Method**: `GET`
- **Response**: Collection object with `children` array (albums or sub-collections).

### Create Collection
- **URL**: `/collections`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "name": "My Portfolio",
    "description": "Best works"
  }
  ```
- **Response**:
  ```json
  { "id": 1, "name": "My Portfolio", ... }
  ```

### Update Collection
- **URL**: `/collections/:id`
- **Method**: `PUT`
- **Body**:
  ```json
  { "name": "New Name", "description": "..." }
  ```
- **Response**:
  ```json
  { "message": "Collection updated", "id": "1" }
  ```

### Delete Collection
- **URL**: `/collections/:id`
- **Method**: `DELETE`
- **Response**:
  ```json
  { "message": "Collection deleted" }
  ```

### Add Item to Collection
- **URL**: `/collections/add`
- **Method**: `POST`
- **Body**:
  ```json
  {
    "collectionId": 1,
    "itemType": "album",  // or "collection"
    "itemId": 2            // ID of the album/collection to add (preferred)
  }
  ```
- **Notes**:
  - `itemId` (preferred) or legacy `itemName` may be used to identify the item.
  - You must own the target collection and the item (or be admin).
- **Response**:
  ```json
  { "message": "Added successfully" }
  ```

### Get Random Image from Collection
- **URL**: `/collections/:id/random`
- **Method**: `GET`
- **Query Params**: `?type=json` (default) or `?type=redirect`
  - `type=json`: Returns the image object metadata.
  - `type=redirect`: Redirects (302) directly to the image file URL.
- **Notes**:
  - This endpoint requires authentication. Using `type=redirect` directly in a plain `<img>` tag is not possible unless you can attach auth headers.
- **Response** (type=json):
  ```json
  {
    "id": 5,
    "filename": "1738021356789-123456.jpg",
    "original_name": "photo.jpg",
    ...
  }
  ```

---

## Images

### Upload Images
- **URL**: `/upload`
- **Method**: `POST`
- **Content-Type**: `multipart/form-data`
- **Body**:
  - `images`: File(s) (binary)
  - `albumId`: ID of the target album
- **Notes**:
  - Max 20 files per request.
  - Allowed MIME types: `image/jpeg`, `image/png`, `image/gif`, `image/webp`.
  - Files are processed individually; failed files are reported in `failures` while the rest are uploaded.
- **Response**:
  ```json
  { "ids": [1, 2], "count": 2, "failures": [] }
  ```

### Get Images
- **URL**: `/images`
- **Method**: `GET`
- **Query Params**:
  - `?albumId=1` (optional filter)
  - `?page=1&pageSize=50` (pagination; `pageSize` max 200)
- **Response**:
  ```json
  { "items": [ /* image objects */ ], "total": 120, "page": 1, "pageSize": 50 }
  ```

### Get Image Details
- **URL**: `/images/:id`
- **Method**: `GET`
- **Response**: Image object with metadata.

### Update Image
- **URL**: `/images/:id`
- **Method**: `PUT`
- **Body**:
  ```json
  { "original_name": "New Name" }
  ```
- **Notes**: Requires ownership (uploader) or admin.
- **Response**: Updated image object.

### Delete Image
- **URL**: `/images/:id`
- **Method**: `DELETE`
- **Notes**: Requires ownership (uploader) or admin. Deletes the file and its DB record; updates the album cover if needed.
- **Response**:
  ```json
  { "message": "Image deleted" }
  ```

---

## Users (Admin Only)

### List Users
- **URL**: `/admin/users`
- **Method**: `GET`
- **Response**: Array of user objects (`id`, `username`, `email`, `phone`, `role`, `created_at`).

### Update User Role
- **URL**: `/admin/users/:id/role`
- **Method**: `PUT`
- **Body**:
  ```json
  { "role": "admin" }  // or "user"
  ```
- **Notes**: Cannot change your own role; cannot demote the last admin.
- **Response**:
  ```json
  { "message": "Role updated" }
  ```

### Delete User
- **URL**: `/admin/users/:id`
- **Method**: `DELETE`
- **Notes**: Cannot delete your own account; cannot delete the last admin.
- **Response**:
  ```json
  { "message": "User deleted" }
  ```

---

## Settings (Admin Only)

### Get Settings
- **URL**: `/settings`
- **Method**: `GET`
- **Response**:
  ```json
  { "allow_registration": "true", "max_users": "100", "website_title": "HMiMG" }
  ```

### Update Settings
- **URL**: `/settings`
- **Method**: `PUT`
- **Body**:
  ```json
  { "allow_registration": "false", "max_users": "50", "website_title": "HMiMG" }
  ```
- **Response**:
  ```json
  { "message": "Settings updated" }
  ```
