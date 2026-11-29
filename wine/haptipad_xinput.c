/*
 * HaptiPad XInput DLL for Wine / CrossOver.
 *
 * Stands in for xinput1_1 ... xinput1_4 and xinput9_1_0 inside a bottle.
 * Gamepad state comes from the HaptiPad bridge on 127.0.0.1:47801 over UDP
 * (see ../PROTOCOL.md) and rumble goes back the same way. Four phones map to
 * the four XInput slots.
 *
 * Windows build: mingw-w64, see Makefile. With -DCP_POSIX the same file builds
 * on Linux or macOS for tests/xinput_harness.c.
 */

#ifdef CP_POSIX
#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

typedef uint32_t DWORD;
typedef uint16_t WORD;
typedef uint8_t BYTE;
typedef int16_t SHORT;
typedef int BOOL;
typedef unsigned int UINT;
typedef uint16_t WCHAR;
typedef WCHAR *LPWSTR;
typedef void *LPVOID;
typedef struct { uint32_t Data1; uint16_t Data2, Data3; uint8_t Data4[8]; } GUID;
typedef int SOCKET;
#define WINAPI
#define INVALID_SOCKET (-1)
#define ERROR_SUCCESS 0
#define ERROR_NOT_SUPPORTED 50
#define ERROR_BAD_ARGUMENTS 160
#define ERROR_DEVICE_NOT_CONNECTED 1167
#define ERROR_EMPTY 4306
#define closesocket close
#else
#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0601
#endif
#define WIN32_LEAN_AND_MEAN
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef SIO_UDP_CONNRESET
#define SIO_UDP_CONNRESET _WSAIOW(IOC_VENDOR, 12)
#endif
#endif

/* ---- XInput types (own names, so no clash with any xinput.h) ---------- */
typedef struct {
    WORD wButtons;
    BYTE bLeftTrigger;
    BYTE bRightTrigger;
    SHORT sThumbLX;
    SHORT sThumbLY;
    SHORT sThumbRX;
    SHORT sThumbRY;
} CP_GAMEPAD;

typedef struct {
    DWORD dwPacketNumber;
    CP_GAMEPAD Gamepad;
} CP_STATE;

typedef struct {
    WORD wLeftMotorSpeed;
    WORD wRightMotorSpeed;
} CP_VIBRATION;

typedef struct {
    BYTE Type;
    BYTE SubType;
    WORD Flags;
    CP_GAMEPAD Gamepad;
    CP_VIBRATION Vibration;
} CP_CAPABILITIES;

typedef struct {
    CP_CAPABILITIES Capabilities;
    WORD VendorId;
    WORD ProductId;
    WORD ProductVersion;
    WORD unk1;
    DWORD unk2;
} CP_CAPABILITIES_EX;

typedef struct {
    BYTE BatteryType;
    BYTE BatteryLevel;
} CP_BATTERY;

typedef struct {
    WORD VirtualKey;
    WCHAR Unicode;
    WORD Flags;
    BYTE UserIndex;
    BYTE HidCode;
} CP_KEYSTROKE;

#define CP_SLOTS 4
#define CP_USER_ANY 0xFF
#define CP_GUIDE 0x0400
#define CP_KEYDOWN 0x0001
#define CP_KEYUP 0x0002

/* ---- protocol --------------------------------------------------------- */
#define CP_PROTO 1
#define T_ATTACH 0x10
#define T_GAME_RUMBLE 0x11
#define T_PAD 0x20
#define CP_PAD_LEN 26
#define CP_DEFAULT_PORT 47801

#define CP_LINK_TIMEOUT_MS 1500  /* no PAD from the bridge this long: no controllers */
#define CP_ATTACH_EVERY_MS 1000
#define CP_RUMBLE_REFRESH_MS 500
#define CP_RUMBLE_TAIL_MS 2000   /* keep re-sending a changed value (even 0) this long */
#define CP_START_WAIT_MS 150     /* first call waits this long for the bridge */

__attribute__((used)) static const char cp_marker[] = "Haptipad-XInput-DLL 0.1.0";

typedef struct {
    int connected;
    CP_GAMEPAD pad;
    DWORD packet;
    int vib_requested;
    WORD vib_left, vib_right;
    WORD sent_left, sent_right;
    uint64_t vib_changed_at, vib_sent_at;
    uint32_t ks_down;
} cp_slot;

static cp_slot g_slot[CP_SLOTS];
static uint64_t g_last_rx;
static unsigned g_rx_count;
static int g_enabled = 1;
static SOCKET g_sock = INVALID_SOCKET;
static struct sockaddr_in g_bridge;
static char g_exe[260];
static volatile int g_ready;   /* 1 = started (with or without a socket) */

/* ---- platform --------------------------------------------------------- */
#ifdef CP_POSIX
static pthread_mutex_t g_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_once_t g_once = PTHREAD_ONCE_INIT;
static void cp_lock(void) { pthread_mutex_lock(&g_mutex); }
static void cp_unlock(void) { pthread_mutex_unlock(&g_mutex); }
static uint64_t cp_now(void)
{
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)ts.tv_nsec / 1000000u;
}
static void cp_sleep(unsigned ms) { usleep(ms * 1000u); }
static uint32_t cp_pid(void) { return (uint32_t)getpid(); }
static void cp_exe_name(char *out, size_t cap)
{
    const char *n = getenv("HAPTIPAD_TEST_EXE");
    snprintf(out, cap, "%s", n ? n : "harness");
}
static const char *cp_getenv(const char *name, char *buf, size_t cap)
{
    const char *v = getenv(name);
    if (!v) return NULL;
    snprintf(buf, cap, "%s", v);
    return buf;
}
static int cp_net_init(void) { return 1; }
static void cp_socket_setup(SOCKET s)
{
    struct timeval tv = { 0, 100 * 1000 };
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof tv);
}
static void cp_pin_module(void) { }
static void *cp_thread_main(void *arg);
static int cp_spawn(void)
{
    pthread_t t;
    if (pthread_create(&t, NULL, cp_thread_main, NULL) != 0) return 0;
    pthread_detach(t);
    return 1;
}
#else
static SRWLOCK g_srw = SRWLOCK_INIT;
static INIT_ONCE g_once = INIT_ONCE_STATIC_INIT;
static void cp_lock(void) { AcquireSRWLockExclusive(&g_srw); }
static void cp_unlock(void) { ReleaseSRWLockExclusive(&g_srw); }
static uint64_t cp_now(void) { return GetTickCount64(); }
static void cp_sleep(unsigned ms) { Sleep(ms); }
static uint32_t cp_pid(void) { return (uint32_t)GetCurrentProcessId(); }
static void cp_exe_name(char *out, size_t cap)
{
    WCHAR path[MAX_PATH];
    DWORD n = GetModuleFileNameW(NULL, path, MAX_PATH);
    const WCHAR *base = path;
    DWORD i;
    if (n == 0 || n >= MAX_PATH) {
        snprintf(out, cap, "unknown.exe");
        return;
    }
    for (i = 0; i < n; i++)
        if (path[i] == L'\\' || path[i] == L'/') base = path + i + 1;
    if (!WideCharToMultiByte(CP_UTF8, 0, base, -1, out, (int)cap, NULL, NULL))
        snprintf(out, cap, "unknown.exe");
}
static const char *cp_getenv(const char *name, char *buf, size_t cap)
{
    DWORD n = GetEnvironmentVariableA(name, buf, (DWORD)cap);
    return (n > 0 && n < cap) ? buf : NULL;
}
static int cp_net_init(void)
{
    WSADATA w;
    return WSAStartup(MAKEWORD(2, 2), &w) == 0;
}
static void cp_socket_setup(SOCKET s)
{
    DWORD timeout = 100;
    BOOL no = FALSE;
    DWORD ret = 0;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, (const char *)&timeout, sizeof timeout);
    /* Windows reports ICMP "port unreachable" as WSAECONNRESET on the next recvfrom. */
    WSAIoctl(s, SIO_UDP_CONNRESET, &no, sizeof no, NULL, 0, &ret, NULL, NULL);
}
static void cp_pin_module(void)
{
    /* The receive thread runs code from this DLL, so the DLL must never unload. */
    HMODULE self;
    GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_PIN,
                       (LPCWSTR)(const void *)&g_ready, &self);
}
static DWORD WINAPI cp_thread_main(LPVOID arg);
static int cp_spawn(void)
{
    HANDLE h = CreateThread(NULL, 0, cp_thread_main, NULL, 0, NULL);
    if (!h) return 0;
    CloseHandle(h);
    return 1;
}
#endif

/* ---- packets ---------------------------------------------------------- */
static WORD rd16(const BYTE *p) { return (WORD)(p[0] | (p[1] << 8)); }
static void wr16(BYTE *p, WORD v) { p[0] = (BYTE)v; p[1] = (BYTE)(v >> 8); }
static void wr32(BYTE *p, uint32_t v)
{
    p[0] = (BYTE)v;
    p[1] = (BYTE)(v >> 8);
    p[2] = (BYTE)(v >> 16);
    p[3] = (BYTE)(v >> 24);
}
static void cp_header(BYTE *p, BYTE type)
{
    memcpy(p, "CPAD", 4);
    p[4] = CP_PROTO;
    p[5] = type;
    p[6] = 0;
    p[7] = 0;
}

static void cp_send(const BYTE *pkt, int len)
{
    if (g_sock == INVALID_SOCKET) return;
    sendto(g_sock, (const char *)pkt, len, 0, (const struct sockaddr *)&g_bridge, sizeof g_bridge);
}

static void cp_send_attach(void)
{
    BYTE pkt[13 + 100];
    size_t len = strlen(g_exe);
    if (len > 100) len = 100;
    cp_header(pkt, T_ATTACH);
    wr32(pkt + 8, cp_pid());
    pkt[12] = (BYTE)len;
    memcpy(pkt + 13, g_exe, len);
    cp_send(pkt, (int)(13 + len));
}

static void cp_send_rumble(unsigned slot, WORD left, WORD right)
{
    BYTE pkt[14];
    cp_header(pkt, T_GAME_RUMBLE);
    pkt[8] = (BYTE)slot;
    pkt[9] = 0;
    wr16(pkt + 10, left);
    wr16(pkt + 12, right);
    cp_send(pkt, (int)sizeof pkt);
}

static void cp_handle_packet(const BYTE *b, int n)
{
    CP_GAMEPAD pad;
    unsigned slot;
    int connected;
    cp_slot *s;

    if (n < CP_PAD_LEN || memcmp(b, "CPAD", 4) != 0 || b[4] != CP_PROTO || b[5] != T_PAD) return;
    slot = b[8];
    if (slot >= CP_SLOTS) return;
    connected = b[9] != 0;
    pad.wButtons = rd16(b + 10);
    pad.bLeftTrigger = b[12];
    pad.bRightTrigger = b[13];
    pad.sThumbLX = (SHORT)rd16(b + 14);
    pad.sThumbLY = (SHORT)rd16(b + 16);
    pad.sThumbRX = (SHORT)rd16(b + 18);
    pad.sThumbRY = (SHORT)rd16(b + 20);

    cp_lock();
    s = &g_slot[slot];
    if (!connected) memset(&pad, 0, sizeof pad);
    if (s->connected != connected || memcmp(&s->pad, &pad, sizeof pad) != 0) {
        s->connected = connected;
        s->pad = pad;
        s->packet++;
    }
    g_last_rx = cp_now();
    g_rx_count++;
    cp_unlock();
}

/* Call with the lock held. Decides whether the rumble value goes out now. */
static int cp_rumble_due(cp_slot *s, uint64_t now, WORD *left, WORD *right)
{
    WORD l, r;
    if (!s->vib_requested) return 0;
    l = g_enabled ? s->vib_left : 0;
    r = g_enabled ? s->vib_right : 0;
    if (l != s->sent_left || r != s->sent_right) {
        s->vib_changed_at = now;
    } else {
        int active = l || r || now - s->vib_changed_at < CP_RUMBLE_TAIL_MS;
        if (!active || now - s->vib_sent_at < CP_RUMBLE_REFRESH_MS) return 0;
    }
    s->sent_left = l;
    s->sent_right = r;
    s->vib_sent_at = now;
    *left = l;
    *right = r;
    return 1;
}

static void cp_flush_rumble(void)
{
    WORD l[CP_SLOTS], r[CP_SLOTS];
    int due[CP_SLOTS];
    uint64_t now = cp_now();
    unsigned i;
    cp_lock();
    for (i = 0; i < CP_SLOTS; i++) due[i] = cp_rumble_due(&g_slot[i], now, &l[i], &r[i]);
    cp_unlock();
    for (i = 0; i < CP_SLOTS; i++)
        if (due[i]) cp_send_rumble(i, l[i], r[i]);
}

static int cp_recv_one(void)
{
    BYTE pkt[512];
    int n;
    if (g_sock == INVALID_SOCKET) return -1;
    n = (int)recvfrom(g_sock, (char *)pkt, (int)sizeof pkt, 0, NULL, NULL);
    if (n > 0) cp_handle_packet(pkt, n);
    return n;
}

static void cp_loop(void)
{
    uint64_t last_attach = cp_now(), last_rumble = 0;
    for (;;) {
        uint64_t now = cp_now(), t0;
        if (now - last_attach >= CP_ATTACH_EVERY_MS) {
            cp_send_attach();
            last_attach = now;
        }
        if (now - last_rumble >= 100) {
            cp_flush_rumble();
            last_rumble = now;
        }
        t0 = cp_now();
        if (cp_recv_one() <= 0 && cp_now() - t0 < 50) cp_sleep(20);  /* error, not a timeout */
    }
}

#ifdef CP_POSIX
static void *cp_thread_main(void *arg)
{
    (void)arg;
    cp_loop();
    return NULL;
}
#else
static DWORD WINAPI cp_thread_main(LPVOID arg)
{
    (void)arg;
    cp_loop();
    return 0;
}
#endif

static void cp_start_once(void)
{
    char buf[32];
    int port = CP_DEFAULT_PORT;
    struct sockaddr_in local;
    SOCKET s;
    uint64_t until;

    if (cp_getenv("HAPTIPAD_PORT", buf, sizeof buf)) {
        int p = atoi(buf);
        if (p > 0 && p < 65536) port = p;
    }
    memset(&g_bridge, 0, sizeof g_bridge);
    g_bridge.sin_family = AF_INET;
    g_bridge.sin_port = htons((unsigned short)port);
    g_bridge.sin_addr.s_addr = htonl(0x7F000001);
    cp_exe_name(g_exe, sizeof g_exe);

    if (!cp_net_init()) goto done;
    s = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (s == INVALID_SOCKET) goto done;
    memset(&local, 0, sizeof local);
    local.sin_family = AF_INET;
    local.sin_addr.s_addr = htonl(0x7F000001);
    local.sin_port = 0;
    if (bind(s, (const struct sockaddr *)&local, sizeof local) != 0) {
        closesocket(s);
        goto done;
    }
    cp_socket_setup(s);
    g_sock = s;
    cp_pin_module();

    /* Announce ourselves and wait briefly for the first refresh, so a game that
       looks for controllers only once at start-up still finds the phone. */
    cp_send_attach();
    until = cp_now() + CP_START_WAIT_MS;
    while (cp_now() < until && g_rx_count < CP_SLOTS) {
        uint64_t t0 = cp_now();
        if (cp_recv_one() <= 0 && cp_now() - t0 < 20) cp_sleep(5);
    }
    if (!cp_spawn()) {
        closesocket(g_sock);
        g_sock = INVALID_SOCKET;
    }
done:
    g_ready = 1;
}

#ifdef CP_POSIX
static void cp_start(void)
{
    if (!g_ready) pthread_once(&g_once, cp_start_once);
}
#else
static BOOL CALLBACK cp_start_cb(PINIT_ONCE once, PVOID param, PVOID *ctx)
{
    (void)once;
    (void)param;
    (void)ctx;
    cp_start_once();
    return TRUE;
}
static void cp_start(void)
{
    if (!g_ready) InitOnceExecuteOnce(&g_once, cp_start_cb, NULL, NULL);
}
#endif

/* Call with the lock held. */
static int cp_live(unsigned i, uint64_t now)
{
    return g_slot[i].connected && g_last_rx != 0 && now - g_last_rx < CP_LINK_TIMEOUT_MS;
}

static int cp_is_live(unsigned i)
{
    int live;
    uint64_t now = cp_now();
    cp_lock();
    live = cp_live(i, now);
    cp_unlock();
    return live;
}

/* ---- XInput API ------------------------------------------------------- */
static DWORD cp_get_state(DWORD idx, CP_STATE *st, int ex)
{
    uint64_t now;
    cp_start();
    if (idx >= CP_SLOTS || !st) return ERROR_BAD_ARGUMENTS;
    now = cp_now();
    cp_lock();
    if (!cp_live(idx, now)) {
        cp_unlock();
        return ERROR_DEVICE_NOT_CONNECTED;
    }
    st->dwPacketNumber = g_slot[idx].packet;
    if (g_enabled) {
        st->Gamepad = g_slot[idx].pad;
        if (!ex) st->Gamepad.wButtons &= (WORD)~CP_GUIDE;
    } else {
        memset(&st->Gamepad, 0, sizeof st->Gamepad);
    }
    cp_unlock();
    return ERROR_SUCCESS;
}

DWORD WINAPI XInputGetState(DWORD idx, CP_STATE *st) { return cp_get_state(idx, st, 0); }

DWORD WINAPI XInputGetStateEx(DWORD idx, CP_STATE *st) { return cp_get_state(idx, st, 1); }

DWORD WINAPI XInputSetState(DWORD idx, CP_VIBRATION *vib)
{
    uint64_t now;
    WORD l = 0, r = 0;
    int send;
    cp_start();
    if (idx >= CP_SLOTS || !vib) return ERROR_BAD_ARGUMENTS;
    now = cp_now();
    cp_lock();
    if (!cp_live(idx, now)) {
        cp_unlock();
        return ERROR_DEVICE_NOT_CONNECTED;
    }
    g_slot[idx].vib_requested = 1;
    g_slot[idx].vib_left = vib->wLeftMotorSpeed;
    g_slot[idx].vib_right = vib->wRightMotorSpeed;
    send = cp_rumble_due(&g_slot[idx], now, &l, &r);
    cp_unlock();
    if (send) cp_send_rumble(idx, l, r);
    return ERROR_SUCCESS;
}

void WINAPI XInputEnable(BOOL enable)
{
    cp_start();
    cp_lock();
    g_enabled = enable ? 1 : 0;
    cp_unlock();
    cp_flush_rumble();
}

static void cp_fill_caps(CP_CAPABILITIES *c)
{
    memset(c, 0, sizeof *c);
    c->Type = 0x01;     /* XINPUT_DEVTYPE_GAMEPAD */
    c->SubType = 0x01;  /* XINPUT_DEVSUBTYPE_GAMEPAD */
    c->Gamepad.wButtons = 0xF3FF;
    c->Gamepad.bLeftTrigger = 0xFF;
    c->Gamepad.bRightTrigger = 0xFF;
    c->Gamepad.sThumbLX = (SHORT)0xFFC0;
    c->Gamepad.sThumbLY = (SHORT)0xFFC0;
    c->Gamepad.sThumbRX = (SHORT)0xFFC0;
    c->Gamepad.sThumbRY = (SHORT)0xFFC0;
    c->Vibration.wLeftMotorSpeed = 0xFF;
    c->Vibration.wRightMotorSpeed = 0xFF;
}

DWORD WINAPI XInputGetCapabilities(DWORD idx, DWORD flags, CP_CAPABILITIES *caps)
{
    (void)flags;
    cp_start();
    if (idx >= CP_SLOTS || !caps) return ERROR_BAD_ARGUMENTS;
    if (!cp_is_live(idx)) return ERROR_DEVICE_NOT_CONNECTED;
    cp_fill_caps(caps);
    return ERROR_SUCCESS;
}

DWORD WINAPI XInputGetCapabilitiesEx(DWORD unk, DWORD idx, DWORD flags, CP_CAPABILITIES_EX *caps)
{
    (void)unk;
    (void)flags;
    cp_start();
    if (idx >= CP_SLOTS || !caps) return ERROR_BAD_ARGUMENTS;
    if (!cp_is_live(idx)) return ERROR_DEVICE_NOT_CONNECTED;
    memset(caps, 0, sizeof *caps);
    cp_fill_caps(&caps->Capabilities);
    caps->VendorId = 0x045E;  /* look like a wired Xbox 360 pad */
    caps->ProductId = 0x028E;
    caps->ProductVersion = 0x0114;
    return ERROR_SUCCESS;
}

DWORD WINAPI XInputGetBatteryInformation(DWORD idx, BYTE type, CP_BATTERY *info)
{
    cp_start();
    if (idx >= CP_SLOTS || !info) return ERROR_BAD_ARGUMENTS;
    if (!cp_is_live(idx)) return ERROR_DEVICE_NOT_CONNECTED;
    if (type == 0) {           /* BATTERY_DEVTYPE_GAMEPAD */
        info->BatteryType = 0x01;   /* BATTERY_TYPE_WIRED */
        info->BatteryLevel = 0x03;  /* BATTERY_LEVEL_FULL */
    } else {                   /* headset: none */
        info->BatteryType = 0x00;
        info->BatteryLevel = 0x00;
    }
    return ERROR_SUCCESS;
}

/* Keystroke keys, by bit: buttons, triggers, then stick directions. */
static const WORD cp_vk[24] = {
    0x5800, 0x5801, 0x5802, 0x5803,  /* A B X Y */
    0x5804, 0x5805, 0x5806, 0x5807,  /* RSHOULDER LSHOULDER LTRIGGER RTRIGGER */
    0x5810, 0x5811, 0x5812, 0x5813,  /* DPAD up down left right */
    0x5814, 0x5815, 0x5816, 0x5817,  /* START BACK LTHUMB_PRESS RTHUMB_PRESS */
    0x5820, 0x5821, 0x5822, 0x5823,  /* LTHUMB up down right left */
    0x5830, 0x5831, 0x5832, 0x5833,  /* RTHUMB up down right left */
};

static uint32_t cp_keys_down(const CP_GAMEPAD *g)
{
    static const WORD btn[16] = {
        0x1000, 0x2000, 0x4000, 0x8000, 0x0200, 0x0100, 0, 0,
        0x0001, 0x0002, 0x0004, 0x0008, 0x0010, 0x0020, 0x0040, 0x0080,
    };
    const int t = 20000;
    uint32_t m = 0;
    int i;
    for (i = 0; i < 16; i++)
        if (btn[i] && (g->wButtons & btn[i])) m |= 1u << i;
    if (g->bLeftTrigger > 30) m |= 1u << 6;
    if (g->bRightTrigger > 30) m |= 1u << 7;
    if (g->sThumbLY > t) m |= 1u << 16;
    if (g->sThumbLY < -t) m |= 1u << 17;
    if (g->sThumbLX > t) m |= 1u << 18;
    if (g->sThumbLX < -t) m |= 1u << 19;
    if (g->sThumbRY > t) m |= 1u << 20;
    if (g->sThumbRY < -t) m |= 1u << 21;
    if (g->sThumbRX > t) m |= 1u << 22;
    if (g->sThumbRX < -t) m |= 1u << 23;
    return m;
}

DWORD WINAPI XInputGetKeystroke(DWORD idx, DWORD reserved, CP_KEYSTROKE *ks)
{
    unsigned first, last, i;
    uint64_t now;
    int any_live = 0;
    (void)reserved;
    cp_start();
    if (!ks || (idx >= CP_SLOTS && idx != CP_USER_ANY)) return ERROR_BAD_ARGUMENTS;
    first = idx == CP_USER_ANY ? 0 : idx;
    last = idx == CP_USER_ANY ? CP_SLOTS - 1 : idx;
    now = cp_now();
    cp_lock();
    for (i = first; i <= last; i++) {
        cp_slot *s = &g_slot[i];
        int live = cp_live(i, now);
        uint32_t cur = (live && g_enabled) ? cp_keys_down(&s->pad) : 0;
        uint32_t diff = cur ^ s->ks_down;
        unsigned bit = 0;
        if (live) any_live = 1;
        if (!diff) continue;
        while (!((diff >> bit) & 1u)) bit++;
        memset(ks, 0, sizeof *ks);
        ks->VirtualKey = cp_vk[bit];
        ks->UserIndex = (BYTE)i;
        ks->Flags = ((cur >> bit) & 1u) ? CP_KEYDOWN : CP_KEYUP;
        s->ks_down ^= 1u << bit;
        cp_unlock();
        return ERROR_SUCCESS;
    }
    cp_unlock();
    return any_live ? ERROR_EMPTY : ERROR_DEVICE_NOT_CONNECTED;
}

DWORD WINAPI XInputGetDSoundAudioDeviceGuids(DWORD idx, GUID *render, GUID *capture)
{
    cp_start();
    if (idx >= CP_SLOTS || !render || !capture) return ERROR_BAD_ARGUMENTS;
    if (!cp_is_live(idx)) return ERROR_DEVICE_NOT_CONNECTED;
    memset(render, 0, sizeof *render);
    memset(capture, 0, sizeof *capture);
    return ERROR_SUCCESS;
}

DWORD WINAPI XInputGetAudioDeviceIds(DWORD idx, LPWSTR render, UINT *render_count, LPWSTR capture,
                                     UINT *capture_count)
{
    cp_start();
    if (idx >= CP_SLOTS) return ERROR_BAD_ARGUMENTS;
    if (!cp_is_live(idx)) return ERROR_DEVICE_NOT_CONNECTED;
    if (render && render_count && *render_count) render[0] = 0;
    if (capture && capture_count && *capture_count) capture[0] = 0;
    if (render_count) *render_count = 0;
    if (capture_count) *capture_count = 0;
    return ERROR_SUCCESS;
}

DWORD WINAPI XInputWaitForGuideButton(DWORD idx, DWORD flags, LPVOID overlapped)
{
    (void)idx;
    (void)flags;
    (void)overlapped;
    return ERROR_NOT_SUPPORTED;
}

DWORD WINAPI XInputCancelGuideButtonWait(DWORD idx)
{
    (void)idx;
    return ERROR_NOT_SUPPORTED;
}

DWORD WINAPI XInputPowerOffController(DWORD idx)
{
    return idx < CP_SLOTS ? ERROR_SUCCESS : ERROR_BAD_ARGUMENTS;
}

DWORD WINAPI XInputGetBaseBusInformation(DWORD idx, LPVOID info)
{
    (void)idx;
    (void)info;
    return ERROR_NOT_SUPPORTED;
}

#ifndef CP_POSIX
BOOL WINAPI DllMain(HINSTANCE inst, DWORD reason, LPVOID reserved)
{
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) DisableThreadLibraryCalls(inst);
    return TRUE;
}
#endif
