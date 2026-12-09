MODULES := rqkit

.PHONY: check
check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	@for m in $(MODULES); do \
		echo "== $$m"; \
		(cd $$m && go vet ./... && go test -race ./... && go mod verify) || exit 1; \
	done
	@echo "check: ok"
