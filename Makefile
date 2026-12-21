SHELL := /bin/bash
.PHONY: setup dev backend frontend build build-backend test lint clean e2e

setup:
	go mod download
	npm --prefix web ci --no-audit --no-fund

dev: build-backend
	@bash scripts/dev.sh

build-backend:
	go build -o bin/stackpilot ./cmd/stackpilot

backend: build-backend
	./bin/stackpilot

frontend:
	npm --prefix web run dev

build: build-backend
	npm --prefix web run build

test:
	go test ./...
	npm --prefix web test

lint:
	go vet ./...
	npm --prefix web run lint
	npm --prefix web run typecheck

e2e: build-backend
	go build -o bin/fakedocker ./internal/docker/dockertest/fakedocker
	npm --prefix web run e2e

clean:
	rm -rf bin/stackpilot bin/fakedocker web/dist web/coverage web/test-results web/playwright-report
