# SPDX-License-Identifier: AGPL-3.0-only

.PHONY: dev dev-backend dev-frontend build build-frontend test test-integration lint licenses

dev-backend:
	cd backend && go run ./cmd/findiff

dev-frontend:
	cd frontend && npm run dev

dev:
	@echo "Run 'make dev-backend' and 'make dev-frontend' in separate terminals,"
	@echo "and 'docker compose -f docker-compose.dev.yml up -d' for seeded test databases."

build-frontend:
	cd frontend && npm install && npm run build
	rm -rf backend/internal/webui/dist
	cp -r frontend/dist backend/internal/webui/dist

build: build-frontend
	cd backend && go build -o ../bin/findiff ./cmd/findiff

test:
	cd backend && go test ./...

test-integration:
	docker compose -f docker-compose.dev.yml up -d --wait
	cd backend && go test -tags=integration ./...
	docker compose -f docker-compose.dev.yml down

lint:
	cd backend && go vet ./...
	cd frontend && npm run lint

# Writes THIRD_PARTY_LICENSES again. Run it after changing Go or npm dependencies.
licenses:
	cd frontend && npm ci
	node scripts/third-party-licenses.mjs
