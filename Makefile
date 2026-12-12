MODULES := . rqkit
FIXTURE := testdata/fixture-quest
TESTER := $(FIXTURE)/challenge/tester
IMAGE := rq-fixture-hello-counter-tester:local
BUILD := .build/fixture-tester
LAB := testdata/fixture-lab-quest
LAB_TESTER := $(LAB)/challenge/tester
LAB_IMAGE := rq-fixture-lab-tester:local
LAB_BUILD := .build/fixture-lab-tester
LAB_NET := testdata/fixture-lab-net-quest
LAB_NET_TESTER := $(LAB_NET)/challenge/tester
LAB_NET_IMAGE := rq-fixture-lab-net-tester:local
LAB_NET_BUILD := .build/fixture-lab-net-tester
ENGINE := testdata/fixture-engine-quest
ENGINE_HELLO := $(ENGINE)/hello
ENGINE_APP := $(ENGINE)/challenge/starters/python-fastapi/app/hello

.PHONY: install-golangci-lint
install-golangci-lint:
	@scripts/install-golangci-lint.sh

.PHONY: check
check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	@for m in $(MODULES); do \
		echo "== $$m"; \
		(cd $$m && go vet ./... && $(CURDIR)/scripts/lint-go.sh . && go test -race ./... && go mod verify) || exit 1; \
	done
	@echo "== $(LAB_TESTER)"
	@go vet ./$(LAB_TESTER) && scripts/lint-go.sh $(LAB_TESTER) && go test -race ./$(LAB_TESTER)
	@echo "== $(LAB_NET_TESTER)"
	@go vet ./$(LAB_NET_TESTER) && scripts/lint-go.sh $(LAB_NET_TESTER) && go test -race ./$(LAB_NET_TESTER)
	@echo "== $(ENGINE_HELLO)"
	@go vet ./$(ENGINE_HELLO) && scripts/lint-go.sh $(ENGINE_HELLO) && go test -race ./$(ENGINE_HELLO)
	@echo "check: ok"

.PHONY: fixture-lab-catalog
fixture-lab-catalog:
	cp $(LAB)/challenge/challenge.yml $(LAB_TESTER)/challenge.yml
	cp $(LAB)/sandbox/seed/app.log $(LAB_TESTER)/app.log
	go run ./$(LAB_TESTER) catalog > $(LAB_TESTER)/messages.en.json

.PHONY: fixture-lab-net-catalog
fixture-lab-net-catalog:
	cp $(LAB_NET)/challenge/challenge.yml $(LAB_NET_TESTER)/challenge.yml
	go run ./$(LAB_NET_TESTER) catalog > $(LAB_NET_TESTER)/messages.en.json

.PHONY: fixture-catalog
fixture-catalog:
	cp $(FIXTURE)/challenge/challenge.yml $(TESTER)/challenge.yml
	go run ./$(TESTER) catalog > $(TESTER)/messages.en.json

.PHONY: fixture-engine-app
fixture-engine-app:
	@CGO_ENABLED=0 GOOS=linux GOARCH=$$(go env GOARCH) go build -trimpath -o $(ENGINE_APP) ./$(ENGINE_HELLO)
	@echo "built hello"

.PHONY: fixture-image
fixture-image:
	@mkdir -p $(BUILD)
	@CGO_ENABLED=0 GOOS=linux GOARCH=$$(go env GOARCH) go build -trimpath -o $(BUILD)/tester ./$(TESTER)
	@cp $(TESTER)/Dockerfile $(BUILD)/Dockerfile
	@docker build -q -t $(IMAGE) $(BUILD) >/dev/null
	@echo "built $(IMAGE)"

.PHONY: fixture-lab-tester-image
fixture-lab-tester-image:
	@mkdir -p $(LAB_BUILD)
	@CGO_ENABLED=0 GOOS=linux GOARCH=$$(go env GOARCH) go build -trimpath $(if $(HANG),-tags hang) -o $(LAB_BUILD)/tester ./$(LAB_TESTER)
	@cp $(LAB_TESTER)/Dockerfile $(LAB_BUILD)/Dockerfile
	@docker build -q -t $(LAB_IMAGE) $(LAB_BUILD) >/dev/null
	@echo "built $(LAB_IMAGE)"

.PHONY: fixture-lab-net-tester-image
fixture-lab-net-tester-image:
	@mkdir -p $(LAB_NET_BUILD)
	@CGO_ENABLED=0 GOOS=linux GOARCH=$$(go env GOARCH) go build -trimpath -o $(LAB_NET_BUILD)/tester ./$(LAB_NET_TESTER)
	@cp $(LAB_NET_TESTER)/Dockerfile $(LAB_NET_BUILD)/Dockerfile
	@docker build -q -t $(LAB_NET_IMAGE) $(LAB_NET_BUILD) >/dev/null
	@echo "built $(LAB_NET_IMAGE)"

.PHONY: box-image
box-image:
	@. lab/box/versions.env && docker build -q --platform linux/$$(go env GOARCH) --build-arg SNAPSHOT=$$SNAPSHOT -t rq-box:local lab/box >/dev/null
	@echo "built rq-box:local"

.PHONY: router-image
router-image: box-image
	@docker build -q --platform linux/$$(go env GOARCH) -t rq-router:local lab/router >/dev/null
	@echo "built rq-router:local"

.PHONY: fixture-lab-images
fixture-lab-images: box-image
	@docker build -q --platform linux/$$(go env GOARCH) -t rq-fixture-lab-datasrv:local testdata/fixture-lab-quest/lab/peers/datasrv >/dev/null
	@echo "built rq-fixture-lab-datasrv:local"

.PHONY: fixture-lab-net-images
fixture-lab-net-images: box-image
	@docker image inspect rq-router:local >/dev/null 2>&1 || $(MAKE) --no-print-directory router-image
	@docker build -q --platform linux/$$(go env GOARCH) -t rq-fixture-lab-net-server:local $(LAB_NET)/lab/peers/server >/dev/null
	@echo "built rq-fixture-lab-net-server:local"

.PHONY: check-docker
check-docker: fixture-image fixture-lab-images router-image fixture-lab-net-images fixture-lab-tester-image fixture-lab-net-tester-image
	@go test -tags e2e -count=1 -timeout 20m ./e2e/... ./internal/stack/...
	@echo "check-docker: ok"

.PHONY: check-iptables
check-iptables:
	@scripts/check-iptables.sh
