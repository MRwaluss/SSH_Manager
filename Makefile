# ssh-manager build file
VERSION ?= 1.1.0
GOARCH  ?= $(shell go env GOARCH)
BIN     := build/ssh-manager
LDFLAGS := -s -w -X main.Version=$(VERSION)
PREFIX  ?= /usr/local

.PHONY: all build test race fuzz vet integration deb install uninstall clean

all: vet test build

build:
	CGO_ENABLED=0 GOARCH=$(GOARCH) go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/ssh-manager

vet:
	gofmt -l . | (! grep .) || (echo "gofmt needed"; exit 1)
	go vet ./...

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

fuzz:
	go test -run XXX -fuzz FuzzWrite -fuzztime 60s ./internal/vt

# End-to-end tests against a real (unprivileged) sshd; needs sshd, tmux, gcc, htop, vim.
integration: build
	bash test/integration/run.sh $(BIN)

deb: build
	bash packaging/build-deb.sh $(BIN) $(VERSION) $(GOARCH)

install: build
	install -Dm755 $(BIN) $(DESTDIR)$(PREFIX)/bin/ssh-manager

uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/ssh-manager

clean:
	rm -rf build dist
