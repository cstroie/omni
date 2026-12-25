BIN      := omni
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
GOFLAGS  := -trimpath
PREFIX   ?= /usr/local
DESTDIR  ?=
export CGO_ENABLED := 0

.PHONY: all build test vet cross dist install install-systemd install-openrc clean

all: vet test build

build:
	go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/omni

test:
	go test ./...

vet:
	go vet ./...

cross:
	GOOS=linux GOARCH=amd64        go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-amd64 ./cmd/omni
	GOOS=linux GOARCH=arm64        go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-arm64 ./cmd/omni
	GOOS=linux GOARCH=arm GOARM=6  go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-armv6 ./cmd/omni
	GOOS=linux GOARCH=arm GOARM=7  go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-armv7 ./cmd/omni
	GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-mipsle ./cmd/omni

# Release tarballs (GNU tar): binary, init files, example config, README.
dist: cross
	@for b in dist/$(BIN)-linux-amd64 dist/$(BIN)-linux-arm64 dist/$(BIN)-linux-armv6 \
		dist/$(BIN)-linux-armv7 dist/$(BIN)-linux-mipsle; do \
		p=$$(basename $$b)-$(VERSION); \
		tar -czf dist/$$p.tar.gz --transform "s,^dist/$(BIN)-linux-[a-z0-9]*$$,$(BIN),;s,^,$$p/," \
			$$b init omni.conf.example README.md LICENSE || exit 1; \
	done
	cd dist && sha256sum *.tar.gz > SHA256SUMS

# Binary + config. Then run install-systemd or install-openrc.
install: build
	install -Dm755 $(BIN) $(DESTDIR)$(PREFIX)/bin/$(BIN)
	install -d -m750 $(DESTDIR)/etc/omni
	[ -e $(DESTDIR)/etc/omni/omni.conf ] || install -m640 omni.conf.example $(DESTDIR)/etc/omni/omni.conf
	@# The service runs as omni: it must be able to enter /etc/omni and read omni.conf.
	@if id omni >/dev/null 2>&1; then \
		chgrp omni $(DESTDIR)/etc/omni $(DESTDIR)/etc/omni/omni.conf; \
	else \
		echo "create the service user: useradd -r -s /sbin/nologin omni  (Alpine: adduser -S -D -H omni)"; \
		echo "then: chgrp omni $(DESTDIR)/etc/omni $(DESTDIR)/etc/omni/omni.conf"; \
	fi

install-systemd:
	install -Dm644 init/omni.service $(DESTDIR)/etc/systemd/system/omni.service
	@echo "systemctl daemon-reload && systemctl enable --now omni"

install-openrc:
	install -Dm755 init/omni.openrc $(DESTDIR)/etc/init.d/omni
	[ -e $(DESTDIR)/etc/conf.d/omni ] || install -Dm644 init/omni.confd $(DESTDIR)/etc/conf.d/omni
	@echo "rc-update add omni default && rc-service omni start"

clean:
	rm -rf $(BIN) dist
