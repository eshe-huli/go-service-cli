.PHONY: run test check verify
run:
	APP_ENV=development AUTH_MODE=local PERMISSIONS=roles LOCAL_ROLES=admin go run ./cmd/api
test:
	go test ./...
check:
	gsvc check
verify:
	gsvc check --verify --strict
