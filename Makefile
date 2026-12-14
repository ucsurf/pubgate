VERSION ?= 0.1.0-dev
LDFLAGS := -X github.com/ucsurf/pubgate/internal/cli.Version=$(VERSION)

.PHONY: build test race vet fmt demo secrets clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/pubgate ./cmd/pubgate

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

fmt:
	@test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)

demo: build
	-./bin/pubgate testdata/repos/push-publish
	./bin/pubgate testdata/repos/hardened
	-./bin/pubgate --strict testdata/repos/warnings-only

secrets:
	gitleaks detect --source . --config .gitleaks.toml --redact

clean:
	rm -rf bin
