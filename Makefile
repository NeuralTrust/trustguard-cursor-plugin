.PHONY: build dist test test-dev-release lint install-local uninstall-local validate-marketplace

LOCAL_PLUGIN_DIR ?= $(HOME)/.cursor/plugins/local/trustguard
VERSION ?= dev

build: ## Build the trustguard-cursor hook binary into ./bin/
	@mkdir -p bin
	go build -trimpath -ldflags "-s -w" -o bin/trustguard-cursor ./cli

# Only the workflow's pinned Go version produces the checksums that end up in
# the bootstraps; locally this is for smoke-testing the cross-compile.
dist: ## Cross-compile every release binary into ./dist/ (VERSION=X.Y.Z)
	@scripts/build-dist.sh $(VERSION)

test: ## Run the test suite
	go test -race ./cli/

test-dev-release: ## Check version selection and the complete Dev plugin in a scratch repo
	python3 -B tests/dev-release.py

lint: ## Vet the sources
	go vet ./cli/

# Cursor rejects a symlink whose target lives outside plugins/local, so the
# plugin has to be copied in. Re-run after every edit, then reload the window.
install-local: ## Install the plugin into ~/.cursor/plugins/local for testing
	@rm -rf "$(LOCAL_PLUGIN_DIR)"
	@mkdir -p "$(LOCAL_PLUGIN_DIR)"
	@cp -R trustguard/ "$(LOCAL_PLUGIN_DIR)/"
	@echo "installed $(LOCAL_PLUGIN_DIR) — run 'Developer: Reload Window' in Cursor"

uninstall-local: ## Remove the locally installed plugin
	@rm -rf "$(LOCAL_PLUGIN_DIR)"
	@echo "removed $(LOCAL_PLUGIN_DIR)"

validate-marketplace: ## Validate manifests against Cursor marketplace schemas
	@npm i --no-save --silent ajv@8 ajv-formats@3 >/dev/null
	@node scripts/validate-marketplace.mjs
