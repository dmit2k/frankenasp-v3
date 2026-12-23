CC ?= cc
CFLAGS ?= -std=c11 -O2 -Wall -Wextra -Wpedantic -Wshadow -Werror
RUNTIME = src/descriptor.c src/io.c src/runtime.c src/factory.c src/state.c src/child.c
MOCK = tests/mock_vendor.c
HEADERS = src/descriptor.h src/io.h src/runtime.h src/factory.h src/state.h
SAN = -std=c11 -g -O1 -Wall -Wextra -Wpedantic -Werror -fno-omit-frame-pointer -DASP_TEST_ONLY
NOBINDER_RENAME = -Dopen=nb_open -Dopenat=nb_openat -Dioctl=nb_ioctl
.PHONY: all test asan ubsan sanitize clean
all: build/runtime_mock
build:
	mkdir -p build
build/runtime_mock: $(RUNTIME) $(MOCK) $(HEADERS) | build
	$(CC) $(CFLAGS) -DASP_TEST_ONLY -o $@ $(RUNTIME) $(MOCK)
build/test_state_env: tests/test_state_env.c launcher/state_env.h | build
	$(CC) $(CFLAGS) -o $@ tests/test_state_env.c
build/test_fd_policy: tests/test_fd_policy.c launcher/fd_policy.c launcher/fd_policy.h | build
	$(CC) $(CFLAGS) -o $@ tests/test_fd_policy.c launcher/fd_policy.c
build/nobinder_host.o: src/nobinder.c | build
	$(CC) $(CFLAGS) $(NOBINDER_RENAME) -c -o $@ src/nobinder.c
build/test_nobinder: tests/test_nobinder.c build/nobinder_host.o | build
	$(CC) $(CFLAGS) -pthread -o $@ tests/test_nobinder.c build/nobinder_host.o
test: all build/test_fd_policy build/test_state_env build/test_nobinder
	./build/test_fd_policy
	./build/test_state_env
	./build/test_nobinder
	python3 tests/test_runtime.py build/runtime_mock
asan: | build
	$(CC) $(SAN) -fsanitize=address -o build/runtime_mock_asan $(RUNTIME) $(MOCK)
	python3 tests/test_runtime.py build/runtime_mock_asan
	$(CC) $(SAN) -fsanitize=address $(NOBINDER_RENAME) -c -o build/nobinder_asan.o src/nobinder.c
	$(CC) $(SAN) -fsanitize=address -pthread -o build/test_nobinder_asan tests/test_nobinder.c build/nobinder_asan.o
	./build/test_nobinder_asan
ubsan: | build
	$(CC) $(SAN) -fsanitize=undefined -fno-sanitize-recover=undefined -o build/runtime_mock_ubsan $(RUNTIME) $(MOCK)
	python3 tests/test_runtime.py build/runtime_mock_ubsan
	$(CC) $(SAN) -fsanitize=undefined -fno-sanitize-recover=undefined $(NOBINDER_RENAME) -c -o build/nobinder_ubsan.o src/nobinder.c
	$(CC) $(SAN) -fsanitize=undefined -fno-sanitize-recover=undefined -pthread -o build/test_nobinder_ubsan tests/test_nobinder.c build/nobinder_ubsan.o
	./build/test_nobinder_ubsan
sanitize: asan ubsan
clean:
	rm -f build/nobinder_host.o build/nobinder_asan.o build/nobinder_ubsan.o build/test_nobinder build/test_nobinder_asan build/test_nobinder_ubsan build/test_fd_policy build/test_state_env build/runtime_mock build/runtime_mock_asan build/runtime_mock_ubsan
