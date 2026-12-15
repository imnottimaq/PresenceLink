// A game-side smoke test, built only in CI.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <string.h>
#ifndef PIPE_PATH
#define PIPE_PATH "\\\\.\\pipe\\discord-ipc-0"
#endif
int main(void) {
    HANDLE pipe = INVALID_HANDLE_VALUE;
    for (int i = 0; i < 200; ++i) {
        pipe = CreateFileA(PIPE_PATH, GENERIC_READ | GENERIC_WRITE, 0, NULL, OPEN_EXISTING, 0, NULL);
        if (pipe != INVALID_HANDLE_VALUE) break;
        Sleep(100);
    }
    if (pipe == INVALID_HANDLE_VALUE) return 1;
    const char data[] = "{\"v\":1,\"client_id\":\"123\"}";
    DWORD header[2] = {0, sizeof(data)-1}, n;
    if (!WriteFile(pipe, header, sizeof(header), &n, NULL) ||
        !WriteFile(pipe, data, sizeof(data)-1, &n, NULL)) return 2;
    char reply[5] = {0};
    DWORD pos = 0;
    while (pos < sizeof(reply)) {
        if (!ReadFile(pipe, reply+pos, sizeof(reply)-pos, &n, NULL) || !n) return 3;
        pos += n;
    }
    CloseHandle(pipe);
    return memcmp(reply, "READY", sizeof(reply)) != 0;
}
