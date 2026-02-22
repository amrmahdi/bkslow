.PHONY: build test install clean docker

build:
	go build -o bkslow ./cmd/bkslow

test:
	go test ./...

install:
	go install ./cmd/bkslow

docker:
	docker build -t bkslow .

clean:
	rm -f bkslow
