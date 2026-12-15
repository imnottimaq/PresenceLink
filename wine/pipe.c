// Run inside the game's Wine prefix. The Linux parent supplies an ephemeral
// loopback address and a random cookie. Never bind a TCP listener in Wine.
#define WIN32_LEAN_AND_MEAN
#include <winsock2.h>
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>

static struct sockaddr_in address;
static char cookie[65];

static int send_all(SOCKET s, const char *data, int size) {
    while (size > 0) {
        int sent = send(s, data, size, 0);
        if (sent <= 0) return 0;
        size -= sent;
        data += sent;
    }
    return 1;
}

static SOCKET dial(char kind) {
    SOCKET s = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (s == INVALID_SOCKET) return s;
    if (connect(s, (struct sockaddr *)&address, sizeof(address)) ||
        !send_all(s, cookie, 64) || !send_all(s, &kind, 1)) {
        closesocket(s);
        return INVALID_SOCKET;
    }
    return s;
}

static DWORD WINAPI watch_parent(void *arg) {
    char b;
    recv((SOCKET)arg, &b, 1, 0);
    ExitProcess(0);
}

struct session { HANDLE pipe; SOCKET socket; };

// A synchronous ReadFile would also block writes on the same pipe handle.
static BOOL transfer(HANDLE pipe, char *buf, DWORD len, DWORD *n, BOOL write) {
    OVERLAPPED op = {0};
    op.hEvent = CreateEvent(NULL, TRUE, FALSE, NULL);
    if (!op.hEvent) return FALSE;
    BOOL ok = write ? WriteFile(pipe, buf, len, n, &op) : ReadFile(pipe, buf, len, n, &op);
    if (!ok && GetLastError() == ERROR_IO_PENDING)
        ok = GetOverlappedResult(pipe, &op, n, TRUE);
    CloseHandle(op.hEvent);
    return ok;
}

static DWORD WINAPI replies(void *arg) {
    struct session *c = arg;
    char buf[16384];
    int n;
    DWORD written;
    while ((n = recv(c->socket, buf, sizeof(buf), 0)) > 0) {
        if (!transfer(c->pipe, buf, n, &written, TRUE) || written != (DWORD)n) break;
    }
    DisconnectNamedPipe(c->pipe);
    return 0;
}

static DWORD WINAPI forward(void *arg) {
    struct session c = {(HANDLE)arg, dial('G')};
    if (c.socket != INVALID_SOCKET) {
        HANDLE reader = CreateThread(NULL, 0, replies, &c, 0, NULL);
        if (reader) {
            char buf[16384];
            DWORD n;
            while (transfer(c.pipe, buf, sizeof(buf), &n, FALSE) && n > 0 &&
                   send_all(c.socket, buf, n)) {}
            shutdown(c.socket, SD_BOTH);
            WaitForSingleObject(reader, INFINITE);
            CloseHandle(reader);
        }
        closesocket(c.socket);
    }
    CloseHandle(c.pipe);
    return 0;
}

int main(void) {
    WSADATA w;
    char port[8];
    if (GetEnvironmentVariableA("PL_COOKIE", cookie, sizeof(cookie)) != 64 ||
        !GetEnvironmentVariableA("PL_PORT", port, sizeof(port)) ||
        WSAStartup(MAKEWORD(2,2), &w)) return 1;
    address.sin_family = AF_INET;
    address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    address.sin_port = htons((u_short)atoi(port));
    SOCKET control = dial('C');
    if (control == INVALID_SOCKET) return 1;
    HANDLE watcher = CreateThread(NULL, 0, watch_parent, (void *)control, 0, NULL);
    if (!watcher) return 1;
    CloseHandle(watcher);
    DWORD flags = PIPE_ACCESS_DUPLEX | FILE_FLAG_FIRST_PIPE_INSTANCE;
    for (;;) {
        HANDLE p = CreateNamedPipeA("\\\\.\\pipe\\discord-ipc-0", flags | FILE_FLAG_OVERLAPPED,
            PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT, PIPE_UNLIMITED_INSTANCES,
            65536, 65536, 0, NULL);
        if (p == INVALID_HANDLE_VALUE) {
            fprintf(stderr, "Cannot create Discord pipe in this prefix (%lu)\n", GetLastError());
            return 1;
        }
        flags = PIPE_ACCESS_DUPLEX;
        OVERLAPPED op = {0};
        DWORD ignored;
        op.hEvent = CreateEvent(NULL, TRUE, FALSE, NULL);
        if (!op.hEvent) return 1;
        BOOL connected = ConnectNamedPipe(p, &op);
        if (!connected) {
            DWORD err = GetLastError();
            connected = err == ERROR_PIPE_CONNECTED ||
                (err == ERROR_IO_PENDING && GetOverlappedResult(p, &op, &ignored, TRUE));
        }
        CloseHandle(op.hEvent);
        if (!connected) {
            CloseHandle(p);
            continue;
        }
        HANDLE t = CreateThread(NULL, 0, forward, p, 0, NULL);
        if (t) CloseHandle(t); else CloseHandle(p);
    }
}
