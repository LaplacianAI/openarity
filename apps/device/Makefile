# device — the team's app on a person's own computer.
#
#   make          list targets
#   make check    everything CI runs, but for what takes a Mac: make mac mac-screen window app

GO            ?= go
COVER_PROFILE := coverage.out
COVER_HTML    := coverage.html
COVER_MIN     := 90

# Tool versions. CI runs `make tools`, so these are the only place a version
# is written down. The same as the other Go apps.
GOLANGCI_VERSION    := v2.15.0
GOVULNCHECK_VERSION := latest

# Every system the shared part is for, whether or not it has a folder yet.
SYSTEMS := darwin/arm64 windows/amd64 linux/amd64 android/arm64 ios/arm64

.DEFAULT_GOAL := help

## help: list available targets
help:
	@grep -hE '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## tools: install the tooling `make check` needs — CI runs this too
tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	@echo "installed with $$($(GO) version)"

## tidy-check: fail if go.mod or go.sum is out of date
tidy-check:
	$(GO) mod tidy -diff

## fmt: apply gofumpt and fix import order
fmt:
	golangci-lint fmt

## fmt-check: fail if anything is unformatted or imports are out of order
fmt-check:
	golangci-lint fmt --diff

## vet: go vet
vet:
	$(GO) vet ./...

## lint: run all linters
lint:
	golangci-lint run

## systems: build the shared part for every system, with no C compiler
#
# What fails here has leaned on one of them. It belongs in that system's
# folder, behind an interface of the shared part.
systems:
	@for s in $(SYSTEMS); do \
	  CGO_ENABLED=0 GOOS=$${s%/*} GOARCH=$${s#*/} $(GO) build ./internal/... || { echo "the shared part does not build for $$s"; exit 1; }; \
	  echo "builds for $$s"; \
	done

## test: run tests with the race detector
test:
	$(GO) test -race ./...

## mac: test what only a Mac has, on a Mac. No window is seen, and nothing has to be allowed
mac:
	$(GO) test -race ./mac/...

## mac-screen: the hands on another program's window, with real keys and clicks
#
# It shows windows and moves the pointer, so not beside someone's work. What
# starts it, as the terminal, has to be allowed to use Accessibility and to
# record the screen.
mac-screen:
	DEVICE_TEST_SCREEN=1 $(GO) test -race -count=1 ./mac/hands

## window: test the Mac's window, which is in Swift. It needs no Xcode, only the Command Line Tools
window:
	swift test --package-path mac/app

# The app's version, as in 1.2.3-beta.4. macOS is told the numbers alone.
VERSION ?= 0.0.0

## app: put the Mac's app together: mac/build/Openarity.app
app:
	mac/scripts/build.sh $(firstword $(subst -, ,$(VERSION)))

## dmg: put the app on a disk image, as people get it: mac/build/Openarity-VERSION.dmg
dmg: app
	mac/scripts/dmg.sh $(VERSION)

## cover: run tests with coverage and fail below the minimum
cover:
	$(GO) test -race -covermode=atomic -coverpkg=./... -coverprofile=$(COVER_PROFILE) ./...
	@$(GO) tool cover -func=$(COVER_PROFILE) | tail -1
	@total=$$($(GO) tool cover -func=$(COVER_PROFILE) | tail -1 | grep -oE '[0-9]+\.[0-9]+'); \
	  awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { \
	    if (t+0 < m+0) { printf "coverage %.1f%% is below the %d%% minimum\n", t, m; exit 1 } \
	  }'

## cover-html: open the annotated coverage report
cover-html: cover
	$(GO) tool cover -html=$(COVER_PROFILE) -o $(COVER_HTML)
	@echo "wrote $(COVER_HTML)"

## vuln: check dependencies against the Go vulnerability database
vuln:
	govulncheck ./...

## check: everything CI runs that needs no Mac
check: tidy-check fmt-check vet lint systems cover vuln

## clean: remove build artefacts
clean:
	rm -f $(COVER_PROFILE) $(COVER_HTML)
	$(GO) clean -testcache

.PHONY: help tools tidy-check fmt fmt-check vet lint systems test mac mac-screen window app dmg cover cover-html vuln check clean
