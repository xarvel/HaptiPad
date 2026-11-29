# HaptiPad XInput DLL. Needs mingw-w64:
#   Debian/Ubuntu: apt install gcc-mingw-w64-x86-64-win32 gcc-mingw-w64-i686-win32
#   macOS:         brew install mingw-w64
CC64 ?= x86_64-w64-mingw32-gcc
CC32 ?= i686-w64-mingw32-gcc
CFLAGS = -O2 -std=gnu11 -Wall -Wextra -fno-ident
LDFLAGS = -shared -s -static-libgcc -Wl,--kill-at -Wl,--enable-stdcall-fixup -Wl,--no-insert-timestamp
LIBS = -lws2_32

DLL64 = ../mac/dlls/x64/haptipad_xinput.dll
DLL32 = ../mac/dlls/x86/haptipad_xinput.dll

all: $(DLL64) $(DLL32)

$(DLL64): haptipad_xinput.c xinput.def
	@mkdir -p $(dir $@)
	$(CC64) $(CFLAGS) -o $@ haptipad_xinput.c xinput.def $(LDFLAGS) $(LIBS)

$(DLL32): haptipad_xinput.c xinput.def
	@mkdir -p $(dir $@)
	$(CC32) $(CFLAGS) -o $@ haptipad_xinput.c xinput.def $(LDFLAGS) $(LIBS)

# Native build of the same code for the end-to-end tests (mac/e2e_test.go)
harness: ../tests/xinput_harness
../tests/xinput_harness: ../tests/xinput_harness.c haptipad_xinput.c
	cc -O1 -g -std=gnu11 -Wall -Wextra -DCP_POSIX -pthread -o $@ ../tests/xinput_harness.c

clean:
	rm -f $(DLL64) $(DLL32) ../tests/xinput_harness

.PHONY: all harness clean
