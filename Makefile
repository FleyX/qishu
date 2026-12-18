GOFILES := cmd internal tests/docker web/embed.go web/dev.go
.PHONY: setup dev api build test lint fmt check
setup:
	go mod download
	cd web && pnpm install --frozen-lockfile

dev:
	cd web && pnpm dev

api:
	go run ./cmd/qishu serve

build:
	cd web && pnpm build
	CGO_ENABLED=0 go build -tags embedded -trimpath -o bin/qishu ./cmd/qishu

test:
	python3 -B -m unittest discover -s deploy/vm
	python3 -B -m unittest discover -s tests/monitor
	go test ./...
	cd web && pnpm test

lint:
	cd web && pnpm exec openapi-typescript ../docs/openapi.yaml -o src/openapi.d.ts --check
	test -z "$$(gofmt -l $(GOFILES))"
	go vet ./...
	cd web && pnpm lint && pnpm exec vue-tsc --noEmit

fmt:
	gofmt -w $(GOFILES)
	cd web && pnpm format

check: lint test build

.PHONY: docker-up docker-rebuild docker-smoke docker-validate docker-clean
docker-up docker-rebuild docker-smoke docker-validate docker-clean:
	bash tests/docker/run.sh $(@:docker-%=%)
