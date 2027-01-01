SHELL := /usr/bin/env bash
.PHONY: test test-docker build package clean release

PLUGIN_NAME := netease-music
WASM_FILE := plugin.wasm

test:
	go test -race ./...
	python3 -m unittest discover -s scripts -p 'test_*.py'

test-docker: package
	bash scripts/docker_test.sh

build:
	GOOS=wasip1 GOARCH=wasm go build -trimpath -buildvcs=false -buildmode=c-shared -o $(WASM_FILE) .

package: build
	zip -X -q - $(WASM_FILE) manifest.json > $(PLUGIN_NAME).ndp

clean:
	rm -f $(WASM_FILE) $(PLUGIN_NAME).ndp

release:
	@if [[ ! "$${V}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$$ ]]; then echo "Usage: make release V=X.X.X [BETA=N]"; exit 1; fi
	gh workflow run create-release.yml -f version=$${V} -f beta=$(BETA)
	@echo "Release v$${V}$$(if [ -n "$(BETA)" ] && [ "$(BETA)" != "0" ]; then echo -beta-$(BETA); fi) workflow triggered. Check progress: gh run list --workflow=create-release.yml"
