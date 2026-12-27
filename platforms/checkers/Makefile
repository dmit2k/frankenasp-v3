CC ?= cc
CFLAGS ?= -std=c11 -O2 -Wall -Wextra -Wpedantic -Wshadow -Werror
RUNTIME = src/descriptor.c src/io.c src/runtime.c src/factory.c src/child.c
MOCK = tests/mock_vendor.c
HEADERS = src/descriptor.h src/io.h src/runtime.h src/factory.h
SAN = -std=c11 -g -O1 -Wall -Wextra -Wpedantic -Werror -fno-omit-frame-pointer -DASP_TEST_ONLY
.PHONY: all test asan ubsan sanitize clean
all: build/runtime_mock
build:
	mkdir -p build
build/runtime_mock: $(RUNTIME) $(MOCK) $(HEADERS) | build
	$(CC) $(CFLAGS) -DASP_TEST_ONLY -o $@ $(RUNTIME) $(MOCK)
build/test_fd_policy: tests/test_fd_policy.c launcher/fd_policy.c launcher/fd_policy.h | build
	$(CC) $(CFLAGS) -o $@ tests/test_fd_policy.c launcher/fd_policy.c
test: all build/test_fd_policy
	./build/test_fd_policy
	python3 tests/test_runtime.py build/runtime_mock
asan: | build
	$(CC) $(SAN) -fsanitize=address -o build/runtime_mock_asan $(RUNTIME) $(MOCK)
	python3 tests/test_runtime.py build/runtime_mock_asan
ubsan: | build
	$(CC) $(SAN) -fsanitize=undefined -fno-sanitize-recover=undefined -o build/runtime_mock_ubsan $(RUNTIME) $(MOCK)
	python3 tests/test_runtime.py build/runtime_mock_ubsan
sanitize: asan ubsan
clean:
	rm -f build/test_fd_policy build/runtime_mock build/runtime_mock_asan build/runtime_mock_ubsan
