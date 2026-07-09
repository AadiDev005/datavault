.PHONY: build clean test cluster node1 node2 node3 status demo

build:
	go build -o bin/datavault ./cmd/datavault

test:
	go vet ./... && go test ./...

clean:
	rm -rf bin data

# Full end-to-end proof (starts its own cluster, asserts, cleans up).
demo:
	./scripts/demo_full.sh

# Start each node in its own terminal (bootstrap node1 first).
node1: build
	./bin/datavault -id node1 -raft 127.0.0.1:12001 -http 127.0.0.1:8001 -data data/node1 -bootstrap

node2: build
	./bin/datavault -id node2 -raft 127.0.0.1:12002 -http 127.0.0.1:8002 -data data/node2 -join 127.0.0.1:8001

node3: build
	./bin/datavault -id node3 -raft 127.0.0.1:12003 -http 127.0.0.1:8003 -data data/node3 -join 127.0.0.1:8001

status:
	@echo "node1:" && curl -s 127.0.0.1:8001/status | head -c 300 && echo
	@echo "node2:" && curl -s 127.0.0.1:8002/status | head -c 300 && echo
	@echo "node3:" && curl -s 127.0.0.1:8003/status | head -c 300 && echo
