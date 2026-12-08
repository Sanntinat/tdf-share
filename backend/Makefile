.PHONY: run test lint sec build fuzz

run: ## API on :8081 (needs OIDC_ISSUER, see .env.example)
	go run ./cmd/tdf-share

test:
	go test -race -cover ./...

lint:
	go vet ./...
	golangci-lint run

sec: ## Static security analysis and known vulnerabilities
	go run github.com/securego/gosec/v2/cmd/gosec@latest ./...
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

fuzz:
	go test -fuzz=FuzzRulesClassify -fuzztime=30s ./internal/classify

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tdf-share ./cmd/tdf-share
