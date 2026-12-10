MODULES := . rqkit
FIXTURE := testdata/fixture-quest
TESTER := $(FIXTURE)/challenge/tester
IMAGE := rq-fixture-hello-counter-tester:local
BUILD := .build/fixture-tester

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
	@echo "check: ok"

.PHONY: fixture-catalog
fixture-catalog:
	cp $(FIXTURE)/challenge/challenge.yml $(TESTER)/challenge.yml
	go run ./$(TESTER) catalog > $(TESTER)/messages.en.json

.PHONY: fixture-image
fixture-image:
	@mkdir -p $(BUILD)
	@CGO_ENABLED=0 GOOS=linux GOARCH=$$(go env GOARCH) go build -trimpath -o $(BUILD)/tester ./$(TESTER)
	@cp $(TESTER)/Dockerfile $(BUILD)/Dockerfile
	@docker build -q -t $(IMAGE) $(BUILD) >/dev/null
	@echo "built $(IMAGE)"

.PHONY: box-image
box-image:
	@. lab/box/versions.env && docker build -q --platform linux/$$(go env GOARCH) --build-arg SNAPSHOT=$$SNAPSHOT -t rq-box:local lab/box >/dev/null
	@echo "built rq-box:local"

.PHONY: fixture-lab-images
fixture-lab-images: box-image
	@docker build -q --platform linux/$$(go env GOARCH) -t rq-fixture-lab-datasrv:local testdata/fixture-lab-quest/lab/peers/datasrv >/dev/null
	@echo "built rq-fixture-lab-datasrv:local"

.PHONY: check-docker
check-docker: fixture-image fixture-lab-images
	@go test -tags e2e -count=1 ./e2e/... ./internal/stack/...
	@echo "check-docker: ok"
