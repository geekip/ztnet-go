.PHONY: web build test check package clean

web:
	sh scripts/build-web.sh

build: web
	SKIP_WEB_BUILD=1 sh scripts/build.sh

test:
	go test ./...

check:
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	go vet ./...
	go test ./...
	npm --prefix web test

package: web
	SKIP_WEB_BUILD=1 sh scripts/package.sh

clean:
	rm -rf dist web/dist
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
