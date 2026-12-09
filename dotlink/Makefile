BIN := dotlink

.PHONY: build test clean

build:
	go build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/dotlink

test:
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test -race ./...

clean:
	rm -f $(BIN)
