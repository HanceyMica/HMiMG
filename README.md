# HMiMG - Private Image Hosting

<div align="center">
  <img src="client-vuetify/public/images/slogan_light.jpg" alt="HMiMG Logo" width="500" />
  <br/>
  <p>A modern, responsive, and private image management gallery.</p>
  <a href="https://github.com/HanceyMica/HMiMG/blob/master/README_zh.md">中文文档</a>
</div>

## Features

- **Nested Collections**: Organize your photos into albums and infinitely nested collections.
- **Privacy First**: Self-hosted solution with secure authentication. Albums, collections and images are isolated per user; optional `FILES_REQUIRE_AUTH` locks file access down to owners. Administrators can mark selected albums as shared (visible and uploadable by every logged-in user) or public-private (administrators authorize regular users one by one to upload; authorized users see only their own uploads, while administrators manage everything).
- **Drag & Drop Upload**: Easy multi-file uploading.
- **Responsive Design**: Works great on desktop and mobile.
- **Dark/Light Mode**: Automatic theme switching based on system preference.
- **Admin Controls**: Manage user registration and system settings.
- **Internationalization (i18n)**: English, Simplified Chinese, and Japanese support.

## Recent Updates

- **Uploaded image access fix**: Uploaded files are now served through `/api/files/*path`, fixing image loading issues after server deployment.
- **Instant refresh after upload**: The library and album pages now refresh after uploads, and the UI jumps to the target album automatically.
- **Image details enhancements**: The image details page now supports renaming images and navigating to the previous/next image.

## Tech Stack

- **Frontend**: Vue 3 + Vuetify 3 + Vite
- **Backend**: Go + Gin + GORM
- **Database**: MySQL / PostgreSQL

## First-Run Installation

HMiMG uses a web installer instead of any default credentials or SQL imports:

1. Create an empty database first (e.g. `hmimg_db`) in your MySQL/PostgreSQL server — the wizard creates all tables, but **not** the database itself.
2. Start HMiMG (see the deployment sections below). Database connection may be left unconfigured in `.env` — the installer collects it.
3. Open the site; you will be redirected to `/install` automatically. The installer UI lives at frontend route `/install`, and it calls backend endpoints under `/api/install/*` (e.g. `GET /api/install/status`).
4. Follow the wizard: environment check → database (test connection, create tables; skipped if already configured via env) → custom admin account (password >= 8 chars) → site settings (title, language, max users, registration).
5. The installer locks itself after completion. Existing deployments (with users already in the DB) are detected and locked automatically on upgrade — no re-install needed.

*Note: If you use Docker Compose, the database is provisioned automatically and the wizard starts at the admin step.*

The install lock is a file in the upload directory (`uploads/.installed.lock`, stored on the data volume in Docker). It is independent of the database, so the installer does **not** reopen when the database is temporarily unreachable. To reinstall (for example after switching to an empty database), delete that file or start the server with `ALLOW_REINSTALL=true`.

## Setup (Local Development)

### Prepare Database
Create an empty database `hmimg_db` (utf8mb4) in your MySQL/PostgreSQL server first — the installer creates tables, but not the database itself.

### Backend (Go)
1. Navigate to `server-go/`.
2. Copy `.env.example` to `.env` and set `JWT_SECRET` (database connection is optional — the installer collects it).
3. Run:
   ```bash
   go mod tidy
   go run .
   ```
   *Server runs on `http://localhost:9108`*

### Frontend (Vuetify)
1. Navigate to `client-vuetify/`.
2. Copy `.env.example` to `.env`.
3. `VITE_API_URL` is optional: the frontend uses the relative path `/api` by default, and the Vite dev server proxies it to the backend on port 9108. Set it only when the browser must call the backend directly, e.g. `VITE_API_URL=https://your-domain.com/api`.
4. Note: `client-vuetify/.env` is a local environment file and is ignored by the repository root `.gitignore`; `client-vuetify/.env.example` is the committed template for it.
5. Run:
   ```bash
   npm install
   npm run dev
   ```
   *Client runs on `http://localhost:9109`*

## Manual Deployment (Production)

### Prepare Database
Create an empty database `hmimg_db` (utf8mb4) on your server before starting the backend — the installer creates tables, but not the database itself.

### Backend (Go)
1. Build the binary:
   ```bash
   cd server-go
   go build -o hmimg-server .
   ```
2. Run in release mode:
   ```bash
   # Linux/macOS
   export GIN_MODE=release
   ./hmimg-server
   
   # Windows (PowerShell)
   $env:GIN_MODE="release"
   .\hmimg-server.exe
   ```

### Frontend (Vuetify)
1. Build the static files:
   ```bash
   cd client-vuetify
   npm run build
   ```
2. The generated files in `dist/` should be served by a web server like Nginx or Apache.
3. Serve the `dist/` folder from the same domain as the API and reverse-proxy `/api` to the backend on port 9108. The frontend uses the relative path `/api` by default, so no API address needs to be configured. If you instead set `VITE_API_URL` in `client-vuetify/.env`, rebuild afterwards because Vite embeds it at build time.

## Docker Deployment

The `master` branch deploys the frontend and backend separately: the frontend is served by an Nginx container and the backend runs on its own, each on its own port.

```bash
# 1. Prepare the environment file with DB_PASSWORD, DB_ROOT_PASSWORD and JWT_SECRET
cp .env.example .env
# 2. Build and start (MySQL + backend + frontend)
docker compose up -d --build
```

- **Client**: `http://localhost:9109` — open this address
- **Server**: `http://127.0.0.1:9108` (API prefix `/api`). The backend only listens on the server's loopback address; the frontend container forwards `/api` requests to it

The MySQL container provisions `hmimg_db` automatically — no manual database creation needed. The site works through a domain name or server IP without configuring an API address: only port 9109 needs to be open. Upgrading from an older release requires fixing the ownership of the uploads volume first. See the [Docker Deployment Guide](docs/docker_guide.md).

## Single-Service Deployment (Frontend Served by Backend, Optional)

Separate deployment is the default on this branch. If you do not need it, the backend can also serve the built frontend directly — one process, one port, no separate web server:

1. Build the frontend with the same-origin API path (`Vite` embeds `VITE_API_URL` at build time):
   ```bash
   cd client-vuetify
   VITE_API_URL=/api npm run build        # Windows PowerShell: $env:VITE_API_URL="/api"; npm run build
   ```
2. Run the backend with `FRONTEND_DIR` pointing at the dist folder:
   ```bash
   cd server-go
   FRONTEND_DIR=../client-vuetify/dist go run .
   # or in .env: FRONTEND_DIR=/path/to/dist
   ```
3. Open `http://your-server:9108` — the SPA and API are served from the same origin. SPA routes fall back to `index.html`; unknown `/api/*` still return JSON 404. For production, ship the binary plus the `dist/` folder (and `uploads/`).

## Documentation
- [API Documentation (English)](docs/api.md)
- [API Documentation (Chinese)](docs/api_zh-cn.md)
- [BaoTa Panel Deployment Guide (Chinese)](docs/bt_deploy.md)
- [Docker Deployment Guide](docs/docker_guide.md)

## License
MIT
