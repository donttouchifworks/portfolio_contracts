BUF := go tool -modfile=tools/buf.mod buf

.PHONY: lint format check-format breaking generate build

lint:
	$(BUF) lint

format:
	$(BUF) format -w

check-format:
	$(BUF) format --diff --exit-code

breaking:
	$(BUF) breaking --against '.git#branch=main'

generate:
	# Start from an empty gen/: files from earlier runs must not mix with fresh output.
	rm -rf gen
	$(BUF) generate
	# gen/ holds generated code, not part of this repository's tools module.
	printf 'module generated\n' > gen/go.mod

build:
	$(BUF) build -o /dev/null
	