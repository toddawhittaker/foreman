# Make targets are described in docs/STACK.md, section 13.
# Go runs locally; golangci-lint and Playwright run in pinned images.

# Your own values (DEPLOY_DIR) live in local.mk, which git ignores.
-include local.mk

# The one toolchain pin: local Go, the build image and CI all use it.
GO_VERSION      := 1.27.4
GO_IMAGE        := golang:1.27.4-trixie@sha256:f18c3d73a184fb0582828510722e723b63a93f7188d11dd223d9be6f6880e65d
LINT_IMAGE      := golangci/golangci-lint:v2.15.0@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481
PLAYWRIGHT_IMAGE := mcr.microsoft.com/playwright:v1.64.1-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f
GAME_IMAGE_1_1  := factoriotools/factorio:1.1.110@sha256:6fb9b7bfb12fb51bf668fce7e29cb1e98053f248201e64dfee870ef73b2f31cb
GAME_IMAGE_2_0  := factoriotools/factorio:2.0.77@sha256:312341f29987b5a6b11f00ba8240192f7564936af9913384d13f7f4c535708ef
GAME_IMAGE_2_1  := factoriotools/factorio:2.1.24@sha256:a0c019b7608975a58f1694de54a2326e13a5aa2d123c18f48e5396181e366e28
GOVULNCHECK     := golang.org/x/vuln/cmd/govulncheck@v1.9.0
COVERAGE_FLOOR  := 70

# Never let the go command fetch a different toolchain.
export GOTOOLCHAIN := local

IMAGE ?= foreman:dev

# What About shows (internal/version): the nearest release tag (empty when the
# history has none) and the commit hash, with "-dirty" after it when tracked
# files have changes. The image build cannot ask git (.dockerignore leaves .git
# out), so they go in as build arguments. A tag name is text anyone who can
# push may choose, so only release tags (v1.2.3) are matched and only the
# characters of a version are kept: the values are safe to put in a command.
# Both stay empty outside a checkout. (VERSION itself names a game version in
# make test-catalogue, so these have their own names, and := keeps a stray
# VERSION in the environment out.)
FOREMAN_VERSION := $(shell git describe --tags --match 'v[0-9]*' 2>/dev/null | tr -cd 'A-Za-z0-9._+-')
FOREMAN_COMMIT  := $(shell sh -c 'c=$$(git rev-parse HEAD 2>/dev/null) || exit 0; git diff-index --quiet HEAD -- 2>/dev/null || c="$$c-dirty"; printf %s "$$c"' | tr -cd 'A-Za-z0-9-')
VERSION_PKG := github.com/toddawhittaker/foreman/internal/version
LDFLAGS := -X $(VERSION_PKG).Version=$(FOREMAN_VERSION) -X $(VERSION_PKG).Commit=$(FOREMAN_COMMIT)

CACHE := $(CURDIR)/.cache
# Tool containers see the repository at its own path and keep caches in .cache/.
DOCKER_RUN := docker run --rm --init -v $(CURDIR):$(CURDIR) -w $(CURDIR) -u $(shell id -u):$(shell id -g) \
	-e HOME=$(CACHE)/home -e GOTOOLCHAIN=local \
	-e GOCACHE=$(CACHE)/go-build -e GOMODCACHE=$(CACHE)/gomod \
	-e GOLANGCI_LINT_CACHE=$(CACHE)/golangci -e npm_config_cache=$(CACHE)/npm

.PHONY: verify verify-fast check-go fmt-check fmt vet lint test test-pkgs test-shards coverage-floor typecheck e2e-slice-test build build-fakegame build-fakeportal build-fakeidp image run e2e e2e-deps e2e-report e2e-times \
	test-game test-game-resources test-catalogue game-images e2e-game demo demo-check vuln ci tidy i18n-hash deploy design-export

verify: check-go fmt-check vet lint test typecheck

# Everything in verify but the unit tests: what a coding agent's Stop hook
# runs (docs/WORKFLOW.md, "Checking a task pull request").
verify-fast: check-go fmt-check vet lint typecheck

# The local toolchain and the build image must be the pinned Go.
check-go:
	@have=$$(go env GOVERSION | sed 's/^go//'); \
	if [ "$$have" != "$(GO_VERSION)" ]; then \
		echo "Your local Go is $$have, but this project pins Go $(GO_VERSION). Install it (see docs/WORKFLOW.md, \"Local development\")."; \
		exit 1; \
	fi
	@case '$(GO_IMAGE)' in golang:$(GO_VERSION)-*) ;; *) \
		echo "GO_IMAGE in the Makefile is not a golang:$(GO_VERSION) image. Bring it in line with GO_VERSION."; exit 1;; esac

fmt-check:
	@out=$$(gofmt -l cmd internal); \
	if [ -n "$$out" ]; then echo "These files need gofmt (run make fmt):"; echo "$$out"; exit 1; fi

fmt:
	gofmt -w cmd internal

vet:
	go vet ./...

lint:
	@mkdir -p $(CACHE)/home
	$(DOCKER_RUN) $(LINT_IMAGE) golangci-lint run ./...

# The web package takes about 11 minutes under -race on a loaded machine,
# past go test's 10-minute default, so the limit is set here with room.
TEST_TIMEOUT ?= 30m

# Local runs draw batches of tests from a queue (POOL_PKGS below) with this
# many workers, each a process, at once. The default, auto, is one per CPU,
# held down so the processes fit in the memory left (3 GiB each, the race
# detector's cost); see RESOLVE_SHARDS below. A number sets the count
# outright. Under CI the default is one process, the plain `go test ./...`
# run; the CI workflow passes TEST_SHARDS=auto to use the pool.
TEST_SHARDS ?= $(if $(CI),1,auto)

# The slow packages whose tests make up the local queue. The order sets who
# goes first in each round of the queue.
POOL_PKGS := ./internal/game ./internal/world ./internal/web

# What `make test` hands the queue (TEST_QUEUE below).
QUEUE_POOL = $(POOL_PKGS)
QUEUE_ALL = ./...
QUEUE_COVER_FLAGS = -covermode=atomic -coverpkg=./internal/...

# How many tests one queued batch holds. Each batch is a new process, so
# small batches balance the workers better but pay the start-up cost (the
# race detector and the coverage counters) more often; large ones the
# reverse.
TEST_BATCH ?= 8

# CI splits the queue across runners. TEST_SLICE=k/m runs only every m-th
# batch by queue position, starting at the k-th, and slice 1 also runs the
# other packages. A slice checks no coverage floor, since it holds only part
# of the counts; it leaves its coverage folders in TEST_COVER_DIR, and
# `make coverage-floor` merges every slice's folders there and checks.
TEST_SLICE ?=
TEST_COVER_DIR ?= $(CACHE)/cover

# Sets cov to a text profile merged from the comma-separated coverage folders
# in dirs, then fails if the total is below COVERAGE_FLOOR.
define CHECK_FLOOR
go tool covdata textfmt -i="$$dirs" -o "$$cov" || exit $$?; \
total=$$(go tool cover -func="$$cov" | awk '/^total:/ { sub("%", "", $$3); print $$3 }'); \
if awk -v t="$$total" -v f=$(COVERAGE_FLOOR) 'BEGIN { exit !(t < f) }'; then \
	echo "Coverage across internal/ is $$total%, below the floor of $(COVERAGE_FLOOR)%."; exit 1; \
fi; \
echo "Coverage across internal/: $$total% (floor $(COVERAGE_FLOOR)%)."
endef

# One queued batch, run by `sh -c` with the fields of a queue line as
# arguments: the package folder, the test binary, the batch name and the
# anchored -test.run pattern. The caller sets POOL_WORK to the work folder.
# The output, and the exit code and seconds, are written there for the report.
define POOL_BATCH
dir=$$1; bin=$$2; id=$$3; run=$$4; t0=$$(date +%s); mkdir "$$POOL_WORK/cov/$$id"; \
( cd "$$dir" && "$$bin" -test.run "$$run" -test.timeout $(TEST_TIMEOUT)$(if $(QUEUE_COVER_FLAGS), -test.gocoverdir="$$POOL_WORK/cov/$$id") ) > "$$POOL_WORK/out/$$id" 2>&1; rc=$$?; \
echo "$$rc $$(( $$(date +%s) - t0 ))" > "$$POOL_WORK/rc/$$id"
endef

# Sets n (the process count) and msg (the count and why) in the shell. For
# a number it checks the number. For auto it counts CPUs, then takes the
# smallest memory headroom it can find: MemAvailable, and for every cgroup v2
# level from this process's own up to the root, the limit (memory.high, or
# memory.max when that is max) minus memory.current. Agents on a shared
# machine run under such a limit, and past memory.high the kernel throttles
# allocations instead of failing them, which is far slower than fewer
# processes. awk does the arithmetic because the values pass 32 bits. With no
# headroom figure at all (not Linux, no cgroup v2), n is the CPU count.
define RESOLVE_SHARDS
n=$(TEST_SHARDS); \
case "$$n" in \
auto) \
	cpus=$$(getconf _NPROCESSORS_ONLN 2>/dev/null); \
	case "$$cpus" in ''|*[!0-9]*|0) cpus=1;; esac; \
	ma=$$(awk '/^MemAvailable:/ { printf "%.0f", $$2 * 1024 }' /proc/meminfo 2>/dev/null); \
	pairs=""; \
	d="/sys/fs/cgroup$$(sed -n 's/^0:://p' /proc/self/cgroup 2>/dev/null)"; d="$${d%/}"; \
	while :; do \
		cur=$$(cat "$$d/memory.current" 2>/dev/null); \
		lim=$$(cat "$$d/memory.high" 2>/dev/null); \
		case "$$lim" in ''|max) lim=$$(cat "$$d/memory.max" 2>/dev/null);; esac; \
		case "$$cur$$lim" in ''|*[!0-9]*) ;; *) pairs="$$pairs $$lim:$$cur";; esac; \
		case "$$d" in /sys/fs/cgroup/*) d="$${d%/*}";; *) break;; esac; \
	done; \
	res=$$(awk -v cpus="$$cpus" -v ma="$$ma" -v pairs="$$pairs" 'BEGIN { have = 0; if (ma != "") { have = 1; m = ma + 0 }; k = split(pairs, p, " "); for (i = 1; i <= k; i++) { split(p[i], q, ":"); h = q[1] - q[2]; if (h < 0) h = 0; if (!have || h < m) m = h; have = 1 }; if (!have) { print cpus, "-"; exit }; c = int(m / 3221225472); if (c > cpus) c = cpus; if (c < 1) c = 1; printf "%d %.1f\n", c, m / 1073741824 }'); \
	n=$${res%% *}; gib=$${res#* }; \
	cpuword=CPUs; if [ "$$cpus" -eq 1 ]; then cpuword=CPU; fi; \
	if [ "$$gib" = "-" ]; then why="$$cpus $$cpuword, memory headroom unknown"; else why="$$cpus $$cpuword, $$gib GiB memory headroom"; fi;; \
*) \
	case "$$n" in ''|*[!0-9]*|0) echo "TEST_SHARDS must be a positive whole number or auto."; exit 1;; esac; \
	why="$(if $(filter file,$(origin TEST_SHARDS)),CI,set by TEST_SHARDS)";; \
esac; \
word=processes; if [ "$$n" -eq 1 ]; then word=process; fi; \
msg="$$n $$word ($$why)"
endef

# Shows how many processes `make test` would use, and why, without testing.
test-shards:
	@$(RESOLVE_SHARDS); echo "$$msg."

# The queued run of `make test` below, shared with `make test-pkgs`. The
# caller sets QUEUE_POOL (the queued packages), QUEUE_ALL (the packages whose
# others run beside the queue) and QUEUE_COVER_FLAGS; with those flags empty
# it collects no coverage and checks no floor.
define TEST_QUEUE
$(RESOLVE_SHARDS); \
slice='$(TEST_SLICE)'; k=1; m=1; \
if [ -n "$$slice" ]; then \
	k=$${slice%%/*}; m=$${slice#*/}; \
	case "$$k/$$m" in */*/*|*[!0-9/]*|/*|*/) echo "TEST_SLICE must look like 1/3."; exit 1;; esac; \
	if [ "$$k" -lt 1 ] || [ "$$k" -gt "$$m" ]; then echo "TEST_SLICE must look like 1/3, with the first number from 1 to the second."; exit 1; fi; \
fi; \
work=$$(mktemp -d) && trap 'rm -rf "$$work"' EXIT && \
mkdir "$$work/bin" "$$work/lists" "$$work/cov" "$$work/cov-other" "$$work/out" "$$work/rc" && \
go test -c -race $(QUEUE_COVER_FLAGS) -o "$$work/bin/" $(QUEUE_POOL) || exit $$?; \
for p in $(QUEUE_POOL); do \
	base=$${p##*/}; \
	(cd "$$p" && "$$work/bin/$$base.test" -test.list '.*' 2>/dev/null) | grep -v '^Benchmark' > "$$work/lists/$$base"; \
	if [ ! -s "$$work/lists/$$base" ]; then echo "Found no tests in $${p#./}." >&2; exit 1; fi; \
	awk -v size=$(TEST_BATCH) '{ r = r (r == "" ? "" : "|") $$0 } NR % size == 0 { print r; r = "" } END { if (r != "") print r }' "$$work/lists/$$base" | \
	{ i=0; while read -r run; do \
		i=$$((i + 1)); \
		printf '%s %s %s %s-%03d %s\n' "$$i" "$${p#./}" "$$work/bin/$$base.test" "$$base" "$$i" "^($$run)\$$"; \
	done; }; \
done > "$$work/queue.in" || exit $$?; \
sort -s -n -k1,1 "$$work/queue.in" | cut -d' ' -f2- | awk -v k="$$k" -v m="$$m" 'NR % m == k % m' > "$$work/queue"; \
batches=$$(wc -l < "$$work/queue"); \
if [ "$$n" -gt "$$batches" ]; then n=$$batches; fi; \
word=workers; if [ "$$n" -eq 1 ]; then word=worker; fi; \
names=$$(echo $(patsubst ./%,%,$(QUEUE_POOL)) | awk '{ s = $$1; for (i = 2; i < NF; i++) s = s ", " $$i; if (NF > 1) s = s " and " $$NF; print s }'); \
part=""; if [ -n "$$slice" ]; then part=" (slice $$slice)"; fi; \
echo "Running $$names as $$batches batches$$part on $$n $$word ($$why)."; \
go list $(QUEUE_POOL) > "$$work/pool.pkgs"; \
pkgs=$$(go list $(QUEUE_ALL) | grep -vxFf "$$work/pool.pkgs"); \
if [ "$$k" -eq 1 ] && [ -n "$$pkgs" ]; then \
	( go test -race -count=1 -timeout $(TEST_TIMEOUT) $(QUEUE_COVER_FLAGS) $$pkgs$(if $(QUEUE_COVER_FLAGS), -args -test.gocoverdir="$$work/cov-other") > "$$work/other.out" 2>&1; echo $$? > "$$work/other.rc" ) & \
else \
	: > "$$work/other.out"; echo 0 > "$$work/other.rc"; \
fi; \
POOL_WORK="$$work" xargs -P "$$n" -n 4 sh -c '$(POOL_BATCH)' sh < "$$work/queue"; \
wait; \
failed=0; \
for p in $(QUEUE_POOL); do \
	base=$${p##*/}; bad=0; count=0; slow=0; tests=0; \
	while read -r dir bin id run; do \
		case "$$id" in "$$base"-*) ;; *) continue;; esac; \
		count=$$((count + 1)); rc=1; secs=0; \
		tests=$$((tests + $$(printf '%s' "$$run" | tr -cd '|' | wc -c) + 1)); \
		read rc secs < "$$work/rc/$$id" || true; \
		if [ "$$rc" -ne 0 ]; then bad=$$((bad + 1)); echo "$$id" >> "$$work/failed"; fi; \
		if [ "$$secs" -gt "$$slow" ]; then slow=$$secs; fi; \
	done < "$$work/queue"; \
	if [ "$$bad" -eq 0 ]; then \
		printf 'ok    %s  %s tests in %s batches  slowest batch %ss\n' "$${p#./}" "$$tests" "$$count" "$$slow"; \
	else \
		printf 'FAIL  %s  %s tests in %s batches, %s failed  slowest batch %ss\n' "$${p#./}" "$$tests" "$$count" "$$bad" "$$slow"; failed=1; \
	fi; \
done; \
cat "$$work/other.out"; \
read rc < "$$work/other.rc" || rc=1; \
if [ "$$rc" -ne 0 ]; then failed=1; fi; \
if [ -s "$$work/failed" ]; then \
	while read -r id; do echo "Output of failed batch $$id:"; cat "$$work/out/$$id"; done < "$$work/failed"; \
fi; \
if [ "$$failed" -ne 0 ]; then exit 1; fi; \
$(if $(QUEUE_COVER_FLAGS),if [ -n "$$slice" ]; then \
	mkdir -p '$(TEST_COVER_DIR)' || exit $$?; \
	if [ "$$batches" -gt 0 ]; then cp -R "$$work"/cov/* '$(TEST_COVER_DIR)'/ || exit $$?; fi; \
	if [ "$$k" -eq 1 ]; then cp -R "$$work/cov-other" '$(TEST_COVER_DIR)/other' || exit $$?; fi; \
	echo "Slice $$slice left its coverage in $(TEST_COVER_DIR); make coverage-floor checks the floor."; \
	exit 0; \
fi; \
cov="$$work/cover.out"; \
dirs=$$(ls -d "$$work"/cov/* "$$work/cov-other" | paste -sd, -); \
$(CHECK_FLOOR),exit 0)
endef

# One race-enabled run gives both the test result and the coverage floor.
ifeq ($(TEST_SHARDS),1)
test:
	@if [ -n '$(TEST_SLICE)' ]; then echo "TEST_SLICE needs the worker pool; set TEST_SHARDS above 1 or to auto."; exit 1; fi
	@cov=$$(mktemp) && trap 'rm -f "$$cov"' EXIT && \
	go test -race -timeout $(TEST_TIMEOUT) -covermode=atomic -coverpkg=./internal/... -coverprofile="$$cov" ./... || exit $$?; \
	total=$$(go tool cover -func="$$cov" | awk '/^total:/ { sub("%", "", $$3); print $$3 }'); \
	if awk -v t="$$total" -v f=$(COVERAGE_FLOOR) 'BEGIN { exit !(t < f) }'; then \
		echo "Coverage across internal/ is $$total%, below the floor of $(COVERAGE_FLOOR)%."; exit 1; \
	fi; \
	echo "Coverage across internal/: $$total% (floor $(COVERAGE_FLOOR)%)."
else
# With more than one worker, the slow packages' test binaries are built once
# and their tests become a queue of small batches, which TEST_SHARDS workers
# draw from one at a time. Each batch is its own process. The other packages
# run beside the pool. Each batch writes coverage to its own folder, and the
# folders are merged before the floor check.
test:
	@$(TEST_QUEUE)
endif

# Runs only the packages in PKGS, with the race detector and no coverage.
# Those in POOL_PKGS go through the queue; the rest run as plain go test.
PKGS_NORM = $(addprefix ./,$(patsubst ./%,%,$(PKGS)))
test-pkgs: QUEUE_POOL = $(filter $(POOL_PKGS),$(PKGS_NORM))
test-pkgs: QUEUE_ALL = $(PKGS_NORM)
test-pkgs: QUEUE_COVER_FLAGS =
test-pkgs:
	@if [ -z '$(strip $(PKGS))' ]; then echo 'make test-pkgs needs PKGS, for example PKGS="./internal/mods ./internal/web".'; exit 1; fi
	@if [ -n '$(TEST_SLICE)' ]; then echo "TEST_SLICE does not apply to make test-pkgs."; exit 1; fi
	@$(if $(QUEUE_POOL),$(TEST_QUEUE),go test -race -count=1 -timeout $(TEST_TIMEOUT) $(PKGS_NORM))

# Merges the coverage that every TEST_SLICE run left in TEST_COVER_DIR and
# checks the floor, as a whole-queue `make test` does.
coverage-floor:
	@dirs=$$(ls -d '$(TEST_COVER_DIR)'/*/ 2>/dev/null | sed 's:/$$::' | paste -sd, -); \
	if [ -z "$$dirs" ]; then echo "Found no coverage in $(TEST_COVER_DIR)."; exit 1; fi; \
	cov=$$(mktemp) && trap 'rm -f "$$cov"' EXIT && \
	$(CHECK_FLOOR)

e2e/node_modules/.package-lock.json: e2e/package.json e2e/package-lock.json
	@mkdir -p $(CACHE)/home
	$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) npm ci --no-audit --no-fund
	@touch $@

e2e-deps: e2e/node_modules/.package-lock.json

typecheck: e2e-deps e2e-slice-test
	$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) npx --no-install tsc --noEmit

# Checks that a slice's file arguments match their own spec file and no other
# (e2e/sliceargs.mjs). It needs only Node, so it installs nothing. The type
# check runs it, so `make verify` and CI's e2e job both do.
e2e-slice-test:
	$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) node --test sliceargs.test.mjs

# BUILD_TAGS is empty but for `make e2e`, which builds in the test hooks
# (internal/web/testhook.go). The image's own build never sets them.
BUILD_TAGS :=
build:
	CGO_ENABLED=0 go build -trimpath -tags '$(BUILD_TAGS)' -ldflags '$(LDFLAGS)' -o bin/foreman ./cmd/foreman

# The fake game for the end-to-end tests. It is never copied into the image.
build-fakegame:
	CGO_ENABLED=0 go build -trimpath -o bin/fakegame ./cmd/fakegame

# The fake mod portal for the end-to-end tests, likewise never in the image.
build-fakeportal:
	CGO_ENABLED=0 go build -trimpath -o bin/fakeportal ./cmd/fakeportal

# The fake OpenID Connect provider for the end-to-end tests, likewise never in the image.
build-fakeidp:
	CGO_ENABLED=0 go build -trimpath -o bin/fakeidp ./cmd/fakeidp

# The two build values on their own, for CI's image build, which calls the
# docker build action rather than make image and so needs the same rules.
.PHONY: foreman-version foreman-commit
foreman-version:
	@printf '%s\n' '$(FOREMAN_VERSION)'

foreman-commit:
	@printf '%s\n' '$(FOREMAN_COMMIT)'

image:
	docker build --build-arg GO_IMAGE=$(GO_IMAGE) --build-arg 'VERSION=$(FOREMAN_VERSION)' --build-arg 'COMMIT=$(FOREMAN_COMMIT)' -t $(IMAGE) .

run:
	@mkdir -p .dev-data
	FOREMAN_GAME_UID=$(shell id -u) FOREMAN_GAME_GID=$(shell id -g) \
		FOREMAN_DATA_DIR=$(CURDIR)/.dev-data FOREMAN_HOST_DATA_DIR=$(CURDIR)/.dev-data \
		go run ./cmd/foreman serve

# SHARD=1/12 runs the first of twelve slices of the tests (CI uses twelve); empty
# runs them all. e2e/shards.mjs packs whole spec files into the slices by the
# measured times in e2e/shard-times.json, and prints --shard=1/12 instead when
# that file is unreadable (locally the slices together still run every test; in CI slice 1
# fails its check below, so the run goes red). Spec files named in E2E_ARGS run besides the slice.
SHARD ?=
# E2E_ARGS passes specs or flags to Playwright, e.g. E2E_ARGS="tests/tips.spec.ts".
E2E_ARGS ?=

# e2e builds Foreman with a release version so the update check (SPEC 13.1) runs; the fake portal answers GitHub.
# The slice's file arguments come one per line and are split by line alone, with globbing off, into the
# shell's argument list, so a space or a bracket in a spec file's name stays inside its one argument.
# Playwright names a blob report by slice only under --shard, so each slice names its own for the report job's merge.
# In CI, slice 1 fails unless the timings read and the slices hold exactly the spec files Playwright itself lists
# (playwright test --list runs no test), so a broken split or a config that hides files shows.
e2e: LDFLAGS := -X $(VERSION_PKG).Version=v0.0.0-e2e -X $(VERSION_PKG).Commit=$(FOREMAN_COMMIT)
e2e: BUILD_TAGS := e2ehooks
e2e: build build-fakegame build-fakeportal build-fakeidp e2e-deps
	$(if $(and $(CI),$(filter 1/%,$(SHARD))),$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) sh -c 'npx --no-install playwright test --list --reporter=json > /tmp/list.json && node shards.mjs --check $(lastword $(subst /, ,$(SHARD))) --playwright /tmp/list.json' && )\
	$(if $(SHARD),slice=$$($(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) node shards.mjs '$(SHARD)') || exit 1; \
	nl=$$(printf '\n_'); IFS=$${nl%_}; set -f; set -- $$slice; unset IFS; set +f; )\
	$(DOCKER_RUN) --ipc=host -e CI $(if $(SHARD),-e PLAYWRIGHT_BLOB_OUTPUT_NAME=report-$(subst /,-of-,$(SHARD)).zip) \
		-w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) npx --no-install playwright test "$$@" $(E2E_ARGS)

# Rewrites e2e/shard-times.json from green CI runs' blob reports, each spec
# file's median time over the runs: make e2e-times RUNS="<run id> <run id> <run id>".
# Each run's latest attempt is used: a re-run's blob reports carry its attempt number.
RUNS ?=
e2e-times: e2e-deps
	@if [ -z '$(RUNS)' ]; then echo 'Name the green runs: make e2e-times RUNS="<run id> <run id> <run id>".'; exit 1; fi
	@mkdir -p $(CACHE)
	d=$$(mktemp -d $(CACHE)/e2e-times.XXXXXX) && trap 'rm -rf "$$d"' EXIT && \
	for r in $(RUNS); do \
		a=$$(gh run view "$$r" --json attempt --jq .attempt) && \
		gh run download "$$r" -p "e2e-blob-$$a-*" -D "$$d/dl-$$r" && mkdir "$$d/$$r" && mv "$$d/dl-$$r"/*/*.zip "$$d/$$r/" && \
		$(DOCKER_RUN) -e PLAYWRIGHT_JSON_OUTPUT_FILE="$$d/$$r.json" -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) \
			npx --no-install playwright merge-reports --reporter=json "$$d/$$r" > /dev/null || exit 1; \
	done && \
	$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) sh -c "node shards.mjs --times $$d/*.json > shard-times.json.new" && \
	mv e2e/shard-times.json.new e2e/shard-times.json
	$(DOCKER_RUN) -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) node shards.mjs --check 12

# CI's report job merges the slices' blob reports from e2e/blob-reports into one
# HTML report (e2e/playwright-report) and e2e/report.json, which .github/ci-timing reads.
e2e-report: e2e-deps
	$(DOCKER_RUN) -e PLAYWRIGHT_HTML_OPEN=never -e PLAYWRIGHT_JSON_OUTPUT_FILE=report.json -w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) npx --no-install playwright merge-reports --reporter=html,json blob-reports

# Foreman runs a world on the plain tag factoriotools/factorio:<version>, so
# the tests do too. A tag can move or be re-pushed, so before a real-game run
# this checks that the host's tag is the image the Makefile pins, by digest.
define CHECK_GAME_IMAGE
	@pinned='$(1)'; tag=$${pinned%@*}; digest=$${pinned#*@}; \
	have=$$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$$tag" 2>/dev/null); \
	case "$$have" in *"@$$digest"*) ;; *) \
		echo "The image $$tag on this host is missing or is not the pinned $$digest."; \
		echo "Fix it with: docker pull $$pinned && docker tag $${tag%:*}@$$digest $$tag"; exit 1;; esac
endef

# The controller against the real Docker daemon and the pinned game images,
# one image at a time (they share the game port, so -p 1 runs the packages one
# after another too). TAG=1.1, 2.0 or 2.1 runs one line. The real-game tests
# cover the latest patch of each line only.
# The images each TAG's tests run: TAG=2.0 and 2.1 include the 2.0.77 to
# 2.1.24 update.
TEST_GAME_USES_ := 1.1 2.0 2.1
TEST_GAME_USES_1.1 := 1.1
TEST_GAME_USES_2.0 := 2.0 2.1
TEST_GAME_USES_2.1 := 2.0 2.1

GAME_GO_TEST = GAME_IMAGE_1_1=$(GAME_IMAGE_1_1) GAME_IMAGE_2_0=$(GAME_IMAGE_2_0) GAME_IMAGE_2_1=$(GAME_IMAGE_2_1) \
	FOREMAN_TEST_GAME_TAG=$(TAG) go test -tags game -count=1 -p 1 -v

# The resource count's tests take most of a run, so they have their own
# target and time limit; test-game runs them after the rest.
GAME_RESOURCE_TESTS := ^TestRealGameD2Resource
GAME_RESOURCES_RUN = $(GAME_GO_TEST) -timeout 90m -run '$(GAME_RESOURCE_TESTS)' ./internal/game/

# Checks TAG and that every image the run needs is on the host, before any
# test starts.
game-images:
	@case "$(TAG)" in ""|1.1|2.0|2.1) ;; *) echo "TAG must be 1.1, 2.0 or 2.1."; exit 1;; esac
	$(if $(filter 1.1,$(TEST_GAME_USES_$(TAG))),$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_1_1)))
	$(if $(filter 2.0,$(TEST_GAME_USES_$(TAG))),$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_2_0)))
	$(if $(filter 2.1,$(TEST_GAME_USES_$(TAG))),$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_2_1)))

# The resource tests run even when the rest fail, and the first failure's
# status is the target's. The game package took 35 minutes on the slowest
# machine it runs on, so the limit is twice that.
test-game: game-images
	status=0; \
	$(GAME_GO_TEST) -timeout 75m -run TestRealGame -skip '$(GAME_RESOURCE_TESTS)' ./internal/game/ ./internal/web/ || status=$$?; \
	$(GAME_RESOURCES_RUN) || second=$$?; \
	[ $$status -ne 0 ] || status=$${second:-0}; \
	exit $$status

test-game-resources: game-images
	$(GAME_RESOURCES_RUN)

# The crash catalogue's scenarios on one pinned image (SPEC 8.7, 8.8):
# make test-catalogue VERSION=2.1.24. Each must be named by its reason.
CATALOGUE_IMAGE = $(firstword $(foreach i,$(GAME_IMAGE_1_1) $(GAME_IMAGE_2_0) $(GAME_IMAGE_2_1),$(if $(findstring :$(VERSION)@,$(i)),$(i))))

test-catalogue:
	@[ -n "$(CATALOGUE_IMAGE)" ] || { echo "VERSION must be a pinned game version: 1.1.110, 2.0.77 or 2.1.24."; exit 1; }
	$(call CHECK_GAME_IMAGE,$(CATALOGUE_IMAGE))
	FOREMAN_TEST_CATALOGUE_VERSION=$(VERSION) $(GAME_GO_TEST) -timeout 20m -run '^TestRealGameCatalogue$$' ./internal/game/

# The phone scenario and the Generate, Clone, settings and new-map flows
# against the real game: Playwright in its pinned image, with the host's
# Docker socket, starts bin/foreman, which starts the pinned 2.1 image (and
# the 1.1 image for a 1.1 world) on a network of this run's own: SPEC 4.4 refuses a game network
# that other containers share, as the default bridge may. The repository is mounted at its own path,
# so the bind paths Foreman gives Docker are the host's. The game is a sibling
# container that Foreman leaves running, so this target removes it, even on failure.
DOCKER_SOCK ?= /var/run/docker.sock

# E2E_GAME_ARGS passes Playwright arguments, such as one spec file. It is
# expanded inside sh -c '...', so a value must not contain a single quote.
E2E_GAME_ARGS ?=

e2e-game: build e2e-deps
	$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_1_1))
	$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_2_1))
	@test -S $(DOCKER_SOCK) || { echo "$(DOCKER_SOCK) is not a Docker socket. Set DOCKER_SOCK to the host's."; exit 1; }
	@mkdir -p $(CACHE)/home $(CACHE)/e2e-game
	@net=foreman-e3game-net-$$$$; \
	clean() { \
		docker ps -aq --filter name=foreman-e3game- | xargs -r docker rm -f -v >/dev/null; \
		docker network rm $$net >/dev/null 2>&1; \
		rm -rf $(CACHE)/e2e-game; }; \
	trap clean EXIT; trap 'exit 130' INT TERM; \
	docker network create $$net >/dev/null && \
	$(DOCKER_RUN) --network $$net -e FOREMAN_E2E_GAME_NETWORK=$$net --ipc=host -v $(DOCKER_SOCK):/var/run/docker.sock --group-add $$(stat -c %g $(DOCKER_SOCK)) \
		-w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) sh -c 'npx --no-install tsc --noEmit -p game && npx --no-install playwright test -c game $(E2E_GAME_ARGS)'

# The product demo video (e2e/demo/demo.spec.ts): a scripted walk through
# the common tasks against the real game images and the real mod portal.
# make demo-check runs it and saves a screenshot after each scene in
# .cache/demo/shots; make demo records it and builds
# .cache/demo/foreman-demo.mp4 with e2e/demo/build.sh, which needs ffmpeg.
# STORY=long records the two-and-a-half-minute storyboard instead, into
# .cache/demo/foreman-demo-long.mp4. Its Claude scene runs the Claude Code
# pinned in e2e/demo/claude in a browser terminal (ttyd, pinned below by
# checksum), signed in with a token from `claude setup-token` held in the
# file DEMO_CLAUDE_TOKEN_FILE. DEMO_MUSIC, when set, is the long cut's music
# track, made from e2e/demo/music-plan.json (docs/STACK.md, section 13).
# Mods download with the factorio.com account in DEMO_FACTORIO_USERNAME and
# DEMO_FACTORIO_TOKEN_FILE (a file holding the token); set them in local.mk.
# The game publishes UDP 34197 on the host, so no other world may be running.
# Like e2e-game, it removes the game containers and the network on exit.
DEMO_FACTORIO_USERNAME ?=
DEMO_FACTORIO_TOKEN_FILE ?=
DEMO_CLAUDE_TOKEN_FILE ?=
DEMO_MUSIC ?=
STORY ?= short
TTYD_URL    := https://github.com/tsl0922/ttyd/releases/download/1.7.7/ttyd.x86_64
TTYD_SHA256 := 8a217c968aba172e0dbf3f34447218dc015bc4d5e59bf51db2f2cd12b7be4f55
$(CACHE)/demo-tools/ttyd:
	@mkdir -p $(@D)
	curl -fsSL -o $@.part $(TTYD_URL)
	echo '$(TTYD_SHA256)  $@.part' | sha256sum -c --quiet
	chmod +x $@.part && mv $@.part $@
e2e/demo/claude/node_modules/.package-lock.json: e2e/demo/claude/package.json e2e/demo/claude/package-lock.json
	@mkdir -p $(CACHE)/home
	$(DOCKER_RUN) -w $(CURDIR)/e2e/demo/claude $(PLAYWRIGHT_IMAGE) npm ci --no-audit --no-fund
	@touch $@
demo-check: DEMO_RECORD := 0
demo: DEMO_RECORD := 1
demo demo-check: build e2e-deps $(if $(filter long,$(STORY)),$(CACHE)/demo-tools/ttyd e2e/demo/claude/node_modules/.package-lock.json)
	$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_2_1))
	$(call CHECK_GAME_IMAGE,$(GAME_IMAGE_1_1))
	@test -S $(DOCKER_SOCK) || { echo "$(DOCKER_SOCK) is not a Docker socket. Set DOCKER_SOCK to the host's."; exit 1; }
	@test -n '$(DEMO_FACTORIO_USERNAME)' && test -r '$(DEMO_FACTORIO_TOKEN_FILE)' || { \
		echo "Set DEMO_FACTORIO_USERNAME and DEMO_FACTORIO_TOKEN_FILE (a file holding the token), for example in local.mk."; exit 1; }
	@test '$(STORY)' != long || test -r '$(DEMO_CLAUDE_TOKEN_FILE)' || { \
		echo "STORY=long needs DEMO_CLAUDE_TOKEN_FILE, a file holding a token from claude setup-token, for example in local.mk."; exit 1; }
	@busy=$$(docker ps --filter publish=34197/udp --format '{{.Names}}'); [ -z "$$busy" ] || { \
		echo "$$busy holds the game port, UDP 34197. Stop that world first: the demo starts its own."; exit 1; }
	@mkdir -p $(CACHE)/home $(CACHE)/demo
	@net=foreman-demo-net-$$$$; \
	clean() { \
		docker ps -aq --filter label=io.github.toddawhittaker.foreman.install=$(CACHE)/demo/data | xargs -r docker rm -f -v >/dev/null; \
		docker network rm $$net >/dev/null 2>&1; \
		rm -rf $(CACHE)/demo/data; }; \
	trap clean EXIT; trap 'exit 130' INT TERM; \
	docker network create $$net >/dev/null && \
	$(DOCKER_RUN) --network $$net -e FOREMAN_DEMO_NETWORK=$$net -e DEMO_RECORD=$(DEMO_RECORD) -e DEMO_STORY=$(STORY) \
		-e FOREMAN_FACTORIO_USERNAME='$(DEMO_FACTORIO_USERNAME)' -e FOREMAN_FACTORIO_TOKEN_FILE=/run/demo-factorio-token \
		-v '$(DEMO_FACTORIO_TOKEN_FILE)':/run/demo-factorio-token:ro \
		$(if $(filter long,$(STORY)),-e DEMO_CLAUDE_TOKEN_FILE=/run/demo-claude-token -v '$(DEMO_CLAUDE_TOKEN_FILE)':/run/demo-claude-token:ro) \
		--ipc=host -v $(DOCKER_SOCK):/var/run/docker.sock --group-add $$(stat -c %g $(DOCKER_SOCK)) \
		-w $(CURDIR)/e2e $(PLAYWRIGHT_IMAGE) sh -c 'npx --no-install tsc --noEmit -p demo && npx --no-install playwright test -c demo' \
		$(if $(filter 1,$(DEMO_RECORD)),&& e2e/demo/build.sh $(CACHE)/demo foreman-demo$(if $(filter long,$(STORY)),-long '$(DEMO_MUSIC)'))

# Build the image from this checkout and recreate only Foreman in a local
# Compose stack, so the proxy, the sign-in outpost and a running game stay up.
# DEPLOY_DIR has no default: the repository names no deployment.
DEPLOY_IMAGE ?= $(IMAGE)
DEPLOY_SERVICE ?= foreman
DEPLOY_TIMEOUT ?= 120
FORCE ?=

deploy:
	@test -n '$(DEPLOY_DIR)' || { \
		echo "DEPLOY_DIR is not set. Set it to the folder of your Compose stack, on the command line or in local.mk"; \
		echo "(docs/WORKFLOW.md, \"Local development\"). Example: make deploy DEPLOY_DIR=/path/to/stack"; exit 1; }
	@test -d '$(DEPLOY_DIR)' || { echo "DEPLOY_DIR '$(DEPLOY_DIR)' is not a folder."; exit 1; }
	@if [ -z '$(FORCE)' ] && [ -n "$$(git status --porcelain)" ]; then \
		echo "This checkout has uncommitted changes, so what runs would match no commit."; \
		echo "Commit them, or run make deploy FORCE=1 to deploy anyway."; exit 1; fi
	$(MAKE) image IMAGE='$(DEPLOY_IMAGE)'
	docker compose --project-directory '$(DEPLOY_DIR)' up -d --no-deps '$(DEPLOY_SERVICE)'
	@cid=$$(docker compose --project-directory '$(DEPLOY_DIR)' ps -q '$(DEPLOY_SERVICE)'); \
	[ -n "$$cid" ] || { echo "The service '$(DEPLOY_SERVICE)' has no container in '$(DEPLOY_DIR)'."; exit 1; }; \
	echo "Waiting up to $(DEPLOY_TIMEOUT) s for $(DEPLOY_SERVICE) to report healthy."; \
	waited=0; \
	while :; do \
		state=$$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}no-healthcheck{{end}}' "$$cid"); \
		[ "$$state" = healthy ] && break; \
		if [ "$$state" = unhealthy ] || [ "$$state" = no-healthcheck ] || [ "$$waited" -ge '$(DEPLOY_TIMEOUT)' ]; then \
			echo "$(DEPLOY_SERVICE) is $$state after $$waited s, so the deploy failed. See: docker logs $$cid"; exit 1; fi; \
		sleep 2; waited=$$((waited + 2)); \
	done; \
	echo "Deployed $(DEPLOY_SERVICE): healthy after $$waited s."; \
	echo "Image ID: $$(docker inspect -f '{{.Image}}' "$$cid")"; \
	echo "Commit:   $$(git rev-parse HEAD)$(if $(FORCE), (FORCE=1: the tree may differ from this commit))"

vuln:
	go run $(GOVULNCHECK) ./...

# Everything CI checks, in one local run.
ci: verify e2e image

tidy:
	go mod tidy

# The component page as a static bundle, one file per group (docs/WORKFLOW.md,
# "Local development"). The folder is this target's own output.
DESIGN_EXPORT_DIR := dist/design

design-export:
	rm -rf $(DESIGN_EXPORT_DIR)
	go run ./cmd/design-export $(DESIGN_EXPORT_DIR)

# After updating every language for a key, record the English it was
# translated from (internal/i18n/translated/<area>.json, SPEC 22.5).
i18n-hash:
	go run ./cmd/i18n-hash
