BINARY  = gl-migrate
CMD     = ./cmd

.PHONY: build run tidy install release

build: tidy
	go build -o $(BINARY) $(CMD)

tidy:
	go mod tidy

run: tidy
	go run $(CMD)

install: tidy
	go install $(CMD)

release: tidy
	mkdir -p dist
	GOOS=linux   GOARCH=amd64 go build -o dist/$(BINARY)-linux-amd64   $(CMD)
	GOOS=darwin  GOARCH=arm64 go build -o dist/$(BINARY)-darwin-arm64  $(CMD)
	GOOS=windows GOARCH=amd64 go build -o dist/$(BINARY)-windows-amd64.exe $(CMD)
