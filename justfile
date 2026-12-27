set shell := ["bash", "-ec"]
set positional-arguments

# List the recipes
default:
    @just --list

# Start a dev server: Go, Nuxt, MongoDB and the embed sidecar. `just dev --help` lists the options
dev *args:
    ./scripts/start.bash "$@"

# Stop the databases of all dev servers and tests of this checkout, and the embed sidecar
down:
    ./scripts/envdown.bash

# Run the Go tests, of all packages or `./path/to/package/... -run Name`
test-server *args:
    ./scripts/test-weblens.bash "$@"

# Run the Playwright tests, all or `--grep 'name'`
test-ui *args:
    ./scripts/test-playwright.bash "$@"

# Run all tests
test: test-server test-ui

# Run golangci-lint and pnpm lint
lint:
    golangci-lint run ./...
    cd weblens-vue/weblens-nuxt && pnpm run lint

# Fix what the linters can fix
lint-fix:
    golangci-lint run --fix ./...
    cd weblens-vue/weblens-nuxt && pnpm run lint:fix

# Run the linters and all tests
precommit: lint test

# Print the coverage of the last Go test run
cover:
    go tool cover -func ./_build/cover/coverage.out

# Open the coverage of the last Go test run
cover-view:
    go tool cover -html ./_build/cover/coverage.out

# Open the coverage of the last Playwright run
cover-ui:
    cd weblens-vue/weblens-nuxt && pnpm run test:e2e:coverage

# Regenerate the Swagger docs and the Go and TypeScript clients
swag *args:
    ./scripts/swaggo.bash "$@"

# Get the libagno.a release that go.mod pins
agno:
    source ./scripts/lib/all.bash && setup_agno

# Build the frontend
gen-ui:
    source ./scripts/lib/all.bash && build_frontend

# Build the Docker image and push it
image *args:
    ./scripts/gogogadgetdocker.bash --push --skip-tests --arch amd64 "$@"

# Build the Docker image
image-test *args:
    ./scripts/gogogadgetdocker.bash --skip-tests --arch amd64 "$@"

# Remove the builds and the Go cache
clean:
    rm -rf ./_build/bin/*
    go clean -cache
    cd weblens-vue/weblens-nuxt && pnpm run clean

# Remove the builds, the Go cache and the data of all dev servers
really-clean: down clean
    rm -rf ./_build
