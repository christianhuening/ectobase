GO ?= go
# proto-breaking compares against origin/main, or against the local main
# branch while the repository has no remote.
BREAKING_AGAINST ?= .git\#branch=$(shell git rev-parse --verify --quiet origin/main >/dev/null 2>&1 && echo origin/main || echo main)

# Go modules in this repository: the core module and the ERI contract module
# (eri/, its own go.mod so providers don't inherit the core's Kubernetes
# dependencies). Every Go target runs once per module, inside its directory,
# so each module is built and tested against its own go.mod.
MODULES := . eri

.PHONY: all
all: build ## Build all packages (run `make generate` separately after changing API types)

.PHONY: generate
generate: ## Run code generation (deepcopy/conversion/defaults/openapi, then ERI protos)
	./hack/update-codegen.sh
	buf generate

.PHONY: docs-reference
docs-reference: ## Write the reference pages of the documentation (docs/reference) from the code
	@set -e; tmp="$$(mktemp -d)"; trap 'rm -rf "$$tmp"' EXIT; \
	$(GO) build -o "$$tmp/bin/" ./cmd/...; \
	buf build --as-file-descriptor-set -o "$$tmp/eri.binpb"; \
	"$$tmp/bin/docgen" -bin "$$tmp/bin" -descriptors "$$tmp/eri.binpb"

.PHONY: build
build: ## Build all packages in every module
	@set -e; for m in $(MODULES); do echo ">> build $$m"; (cd $$m && $(GO) build ./...); done

.PHONY: fmt
fmt: ## Format sources in every module
	@set -e; for m in $(MODULES); do (cd $$m && $(GO) fmt ./...); done

.PHONY: vet
vet: ## Run go vet in every module
	@set -e; for m in $(MODULES); do echo ">> vet $$m"; (cd $$m && $(GO) vet ./...); done

.PHONY: lint
lint: ## Run buf lint and golangci-lint in every module
	buf lint
	@set -e; for m in $(MODULES); do echo ">> lint $$m"; (cd $$m && golangci-lint run ./...); done

.PHONY: proto-breaking
proto-breaking: ## Check the ERI protos for breaking changes against $(BREAKING_AGAINST)
	buf breaking --against '$(BREAKING_AGAINST)'

.PHONY: tidy
tidy: ## Tidy every module
	@set -e; for m in $(MODULES); do (cd $$m && GOWORK=off $(GO) mod tidy); done

.PHONY: test
test: ## Run tests in every module (under envtest)
	@set -e; for m in $(MODULES); do echo ">> test $$m"; (cd $$m && $(GO) test ./... $(testargs)); done

# What disks cost that running Machines get and lose, on the simulator (docs/contribute/benchmark.md).
# SIM_BENCH_RUN is a pattern of the tests, SIM_BENCH_FLAGS other flags of ./test/load.
SIM_BENCH_RUN ?= DiskMoves|DiskCost|DisksAtOnce|DiskBurst|DisksAfterCentral
SIM_BENCH_FLAGS ?=
SIM_BENCH_DIR ?= artifacts/bench/$(shell date +%Y%m%d-%H%M%S)

.PHONY: sim-bench
sim-bench: SIM_BENCH_DIR := $(SIM_BENCH_DIR)
sim-bench: ## Measure disks that running Machines get and lose, on the simulator, into SIM_BENCH_DIR
	@mkdir -p "$(SIM_BENCH_DIR)"
	$(GO) test ./test/load -run '^Test($(SIM_BENCH_RUN))$$' -count=1 -v -timeout 3h -load.out "$(abspath $(SIM_BENCH_DIR))/results.jsonl" $(SIM_BENCH_FLAGS) \
		> "$(SIM_BENCH_DIR)/results.txt" 2>&1 || { tail -20 "$(SIM_BENCH_DIR)/results.txt"; exit 1; }
	@$(MAKE) --no-print-directory sim-bench-report SIM_BENCH_DIR="$(SIM_BENCH_DIR)"

.PHONY: sim-bench-report
sim-bench-report: ## The results in SIM_BENCH_DIR as a table; BASELINE=DIR compares them with those of DIR
	@$(GO) run ./test/load/report "$(SIM_BENCH_DIR)/results.jsonl" $(if $(BASELINE),"$(BASELINE)/results.jsonl")

.PHONY: test-vmtest
test-vmtest: ## Run the test of lib/vmtest.nix, with VMs, or with VMTEST_MACHINES=containers (needs /dev/kvm, no root)
	ECTOBASE_VMTEST_GREETING="two words" vmtest vm-library

# The package whose vendor directory nix/vendor-hash pins.
VENDOR_PACKAGE := ectobase

# TLC comes from the dev shell (flake.nix, pinned by flake.lock); outside it,
# the targets enter it. TLC_HEAP and TLC_OFFHEAP size TLC's memory (check.sh).
MODELS_SHELL := $(if $(shell command -v tlc 2>/dev/null),,nix develop .#models --command)

# What CI runs, in groups (hack/ci.sh): make ci lists them, make ci GROUP=unit runs one.
.PHONY: ci
ci: ## Run a group of CI, GROUP=NAME, or list the groups
	hack/ci.sh $(if $(GROUP),run $(GROUP),list)

.PHONY: models models-quick models-mutations
models: ## Model-check every TLA+ configuration, or MODELS=quick|mutations (models/tla)
	$(MODELS_SHELL) models/tla/check.sh $(or $(MODELS),full)

models-quick: ## Model-check the quick set (models/tla)
	$(MODELS_SHELL) models/tla/check.sh quick

models-mutations: ## Run the model mutation checks (a change to a safety mechanism)
	$(MODELS_SHELL) models/tla/check.sh mutations

.PHONY: eri-version check-eri-version
eri-version: ## Require the last commit of eri/ in go.mod, for the modules that depend on core (on main, after a change of eri/; the workflow eri-version does it)
	hack/eri-version.sh set
	$(MAKE) vendor-hash

check-eri-version: ## Check that go.mod requires HEAD's eri/
	hack/eri-version.sh check

.PHONY: vendor-hash
vendor-hash: ## Set nix/vendor-hash to the Go modules of go.mod and go.sum (after every change of them)
	hack/update-vendor-hash.sh $(VENDOR_PACKAGE)

.PHONY: cert-manager-hashes
cert-manager-hashes: ## Set the hashes in nix/cert-manager.json to those of the version there
	hack/update-cert-manager.sh

.PHONY: test-nix-eri
test-nix-eri: ## Check that the Nix build compiles the working tree's eri/ (breaks it, expects nix build to fail, restores it)
	hack/test-nix-eri.sh

# The images (flake outputs image-<name>): ghcr.io/ectobase/<name>:<revision>.
IMAGES := ectobase-apiserver ectobase-controller-manager ectobase-cell-agent ectobase-cell-scheduler ectobase-cell-controller-manager ectobase-computelet

.PHONY: images
images: ## Build every image with Nix and load it into Docker
	@set -e; for i in $(IMAGES); do docker load -i "$$(nix build --no-link --print-out-paths .#image-$$i)"; done

.PHONY: test-images
test-images: images ## Run each image's binary with --help
	@set -e; for i in $(IMAGES); do \
		ref="ghcr.io/ectobase/$$i:$$(nix eval --raw .#image-$$i.imageTag)"; \
		out="$$(docker run --rm "$$ref" --help 2>&1)" || { echo "$$ref --help failed: $$out"; exit 1; }; \
		test -n "$$out" || { echo "$$ref --help printed nothing"; exit 1; }; \
		echo "ok $$ref"; \
	done

.PHONY: push-images
push-images: images ## Push every image to ghcr.io (for CI; needs a login)
	@set -e; for i in $(IMAGES); do docker push "ghcr.io/ectobase/$$i:$$(nix eval --raw .#image-$$i.imageTag)"; done

CHART := deploy/helm/ectobase

.PHONY: test-chart
test-chart: ## Lint, render and validate the chart (kubeconform, Kubernetes 1.33) and compare its golden files
	hack/test-chart.sh $(CHART) ectobase-system central cell

.PHONY: chart-golden
chart-golden: ## Rewrite the chart's golden files (deploy/helm/testdata) from its renders
	UPDATE_GOLDEN=1 hack/test-chart.sh $(CHART) ectobase-system central cell

.PHONY: kind-smoke
kind-smoke: images ## Install the chart into new kind clusters (central and a cell) and check them (deletes them again)
	hack/kind-smoke.sh

.PHONY: cert-manager-smoke
cert-manager-smoke: images ## Have a real cert-manager issue, renew and re-key a cell's certificates in a new kind cluster (deletes it again)
	hack/cert-manager-smoke.sh

# The sibling checkouts make dev-workspace puts into ../go.work. Add
# apiserver-kit to work on it too (its checkout is the v0.6.0-based fork).
WORKSPACE_MODULES ?= ectobase ectobase/eri ectobase-provider-ceph ectobase-provider-cloud-hypervisor ectobase-provider-evpn

.PHONY: dev-workspace
dev-workspace: ## Write ../go.work using the sibling checkouts, for local multi-repo work (untracked; GOWORK=off ignores it)
	hack/dev-workspace.sh $(WORKSPACE_MODULES)
