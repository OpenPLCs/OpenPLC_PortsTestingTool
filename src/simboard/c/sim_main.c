/*
 * A simulated board: every TestCase/porttool source compiled unchanged on a
 * PC, talking over a pipe; only the stubs underneath are fake. So the panel
 * meets the real protocol. It is NOT evidence about a board: the stubs model an
 * ideal unit with every peer plugged in.
 *
 * Differences from PortTool_Run() that matter:
 *
 *   - the command channel is stdin/stdout rather than UART4 on interrupt, so
 *     the ring buffer and rx_errors path are not exercised here
 *   - the clock is the wall clock rather than the HAL tick
 *   - stimulate() plays the peers: it answers the loop=link ports the way the
 *     RS485 adapter, the CAN adapter and a TCP peer would
 *   - except that a real TCP client on 127.0.0.1:<eth port> replaces the
 *     played eth peer, so PortTool's own peer runs end to end against the
 *     firmware - how mode=mirror gets measured here (PORTTOOL-FLOW.md B.9)
 *
 * Build: start.sh sim   (sources.txt, the same list T4-01 compiles)
 */

/* Linux libcs hide clock_gettime / nanosleep under -std=c11. Not on macOS:
 * there it hides INADDR_LOOPBACK. */
#if defined(__linux__)
#define _POSIX_C_SOURCE 200809L
#endif

/* The version pt.id / pt.caps report: SIM_VERSION when the simulated world
 * asks for older firmware (decision 229), else the one built in. */
#include <stdlib.h>
static const char *sim_version(void);
#define PORTTOOL_SIM_VERSION sim_version()

#include "porttool.c"

static const char *sim_version(void)
{
    const char *v = getenv("SIM_VERSION");
    return (v != NULL && v[0] != '\0') ? v : porttool_version_built;
}

#include "relay.h"
#include "port_dout.h"
#include "port_adc.h"
#include "lwip_fake.h"
#include "usb_device.h"
#include "usbd_def.h"

#include <pthread.h>
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
#include <time.h>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <timeapi.h>   /* timeBeginPeriod: 1 ms Sleep granularity (links -lwinmm) */
#include <io.h>
#include <fcntl.h>
typedef SOCKET sock_t;
#define SOCK_NONE INVALID_SOCKET
#define sock_close closesocket
static int sock_would_block(void) { return WSAGetLastError() == WSAEWOULDBLOCK; }
static void sock_nonblock(sock_t s) { u_long on = 1; ioctlsocket(s, FIONBIO, &on); }
#else
#include <unistd.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <arpa/inet.h>
#include <sys/socket.h>
typedef int sock_t;
#define SOCK_NONE (-1)
#define sock_close close
static int sock_would_block(void) { return errno == EAGAIN || errno == EWOULDBLOCK; }
static void sock_nonblock(sock_t s) { fcntl(s, F_SETFL, fcntl(s, F_GETFL, 0) | O_NONBLOCK); }
#endif

extern uint8_t  test_din_bits;
extern uint32_t test_vdda_mv;
extern uint32_t test_ain_raw[PORT_AIN_COUNT];
extern uint32_t test_ain_mv[PORT_AIN_COUNT];
extern uint32_t test_temp_mv[PORT_TEMP_COUNT];
extern uint32_t test_uid_words[3];
extern int      test_knx_bus;
extern uint32_t test_knx_noise_pps;

extern uint32_t test_dout_duty[PORT_DOUT_COUNT];

extern int      test_eth_link;      /* the PHY's own link bit, read over MDIO */

extern char     test_rs485_sent[256];
extern uint32_t test_rs485_sent_len;
extern void     test_rs485_reply(const char *line);

extern void     test_set_tick(uint32_t ms);
/* The CAN analyser window's wire (PORTTOOL-FLOW.md C.3.7): self-loopback off
 * while it is open, its frames injected as if they came off the bus. */
extern int      test_can_loopback;
extern void     test_can_inject(uint32_t id, const uint8_t *data, uint8_t len);
extern int      test_rtc_runs;
extern int      test_knx_bus;       /* 0 ok, 1 dead */
extern int      test_knx_loopback;
extern int      test_can_silent;
extern void   (*test_tick_hook)(void);

/* ---- sim.cut ------------------------------------------------------------
 * A port's cable out for a while, then back on its own: the recover items'
 * stand-in for a person's hands (PORTTOOL-FLOW.md C.3.6 「断开恢复」). */

enum { CUT_ETH, CUT_USB, CUT_RS232, CUT_RS485, CUT_CAN, CUT_KNX, CUT_N };
static const char *const cut_name[CUT_N] = { "eth", "usb", "rs232", "rs485", "can", "knx" };
static uint64_t     cut_until[CUT_N];
static volatile int cut_on[CUT_N];   /* the reader thread reads rs232's */

/* ---- the command channel ------------------------------------------------
 * A reader thread: the same code for a pipe or a console on every platform;
 * the queue is the only shared state. */

#define QDEPTH 32

static pthread_mutex_t q_lock = PTHREAD_MUTEX_INITIALIZER;
static char            q[QDEPTH][PORTTOOL_LINE_MAX];
static int             q_head, q_tail;
static volatile int    input_closed;
static volatile int    input_heard;   /* any line, empty ones too: the line-rate keepalive */

static void *reader(void *arg)
{
    char line[PORTTOOL_LINE_MAX * 2];

    (void)arg;
    while (fgets(line, sizeof(line), stdin) != NULL) {
        size_t n = strlen(line);
        while (n > 0 && (line[n - 1] == '\n' || line[n - 1] == '\r')) {
            line[--n] = '\0';
        }
        if (cut_on[CUT_RS232]) {
            continue;   /* the cable is out: nothing arrives */
        }
        input_heard = 1;
        if (n == 0) {
            continue;
        }
        /* Truncated to the board's line limit, never wrapped into a second
         * command (the board drops an overlong line whole). */
        if (n >= PORTTOOL_LINE_MAX) {
            n = PORTTOOL_LINE_MAX - 1;
        }

        pthread_mutex_lock(&q_lock);
        int next = (q_head + 1) % QDEPTH;
        if (next != q_tail) {
            memcpy(q[q_head], line, n);
            q[q_head][n] = '\0';
            q_head = next;
        }
        /* A full queue drops the newest, as the board's ring does. */
        pthread_mutex_unlock(&q_lock);
    }
    input_closed = 1;
    return NULL;
}

static int next_command(char *out, size_t out_len)
{
    int got = 0;

    pthread_mutex_lock(&q_lock);
    if (q_tail != q_head) {
        snprintf(out, out_len, "%s", q[q_tail]);
        q_tail = (q_tail + 1) % QDEPTH;
        got = 1;
    }
    pthread_mutex_unlock(&q_lock);
    return got;
}

/* ---- the clock ---------------------------------------------------------- */

static uint64_t wall_ms(void)
{
#ifdef _WIN32
    return (uint64_t)GetTickCount64();
#else
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)(ts.tv_nsec / 1000000);
#endif
}

static void nap_ms(unsigned ms)
{
#ifdef _WIN32
    Sleep(ms);
#else
    struct timespec ts = { ms / 1000u, (long)(ms % 1000u) * 1000000L };
    nanosleep(&ts, NULL);
#endif
}

/* ---- the peers ----------------------------------------------------------
 * Every loop=link port is answered the way its real peer would: the number
 * sent straight back (DECISIONS.md 18). */

/* Reads the last complete decimal number out of a buffer the board wrote. */
static int last_number(const char *buf, uint32_t len, uint32_t *out)
{
    int have = 0;
    uint32_t acc = 0;
    int in_num = 0;

    for (uint32_t i = 0; i < len; i++) {
        char c = buf[i];
        if (c >= '0' && c <= '9') {
            acc = acc * 10u + (uint32_t)(c - '0');
            in_num = 1;
        } else if (in_num) {
            *out = acc; have = 1; acc = 0; in_num = 0;
        }
    }
    if (in_num) { *out = acc; have = 1; }
    return have;
}

static void peer_rs485(void)
{
    char line[32];
    uint32_t v;

    if (test_rs485_sent_len == 0u) {
        return;
    }
    if (cut_on[CUT_RS485]) {
        test_rs485_sent_len = 0;
        test_rs485_sent[0] = '\0';
        return;
    }
    if (last_number(test_rs485_sent, test_rs485_sent_len, &v)) {
        snprintf(line, sizeof(line), "%lu", (unsigned long)v);
        test_rs485_reply(line);
    }
    test_rs485_sent_len = 0;
    test_rs485_sent[0] = '\0';
}

/* ---- the eth bridge -----------------------------------------------------
 *
 * A real listener on 127.0.0.1 at the port the session bound. Once a client
 * connects it takes the session's one client slot and every byte crosses for
 * real; with none, peer_eth() below plays the peer as before.
 */
static sock_t   br_listen = SOCK_NONE;
static sock_t   br_client = SOCK_NONE;
static uint16_t br_port;

/* A client on the eth bridge means a transfer is live: the superloop then
 * spins at the clock's finest step instead of the idle nap, so throughput and
 * round-trip are not pinned to the 5 ms (really ~15.6 ms on Windows) pass rate
 * the idle board is happy with. */
static int eth_transfer_active(void) { return br_client != SOCK_NONE; }

static void bridge_write(const void *data, u16_t len)
{
    const char *p = (const char *)data;
    int left = len;

    if (cut_on[CUT_ETH]) {
        return;     /* lost on the pulled cable */
    }
    while (left > 0 && br_client != SOCK_NONE) {
        int n = send(br_client, p, left, 0);
        if (n > 0) {
            p += n;
            left -= n;
        } else if (n < 0 && sock_would_block()) {
            nap_ms(1);
        } else {
            return;
        }
    }
}

static void bridge_drop_client(void)
{
    if (br_client != SOCK_NONE) {
        sock_close(br_client);
        br_client = SOCK_NONE;
    }
    test_eth_on_write = NULL;
    test_eth_sndbuf_open = 0;
}

static void bridge_close(void)
{
    bridge_drop_client();
    if (br_listen != SOCK_NONE) {
        sock_close(br_listen);
        br_listen = SOCK_NONE;
    }
    br_port = 0;
}

static void bridge_eth(void)
{
    /* Drained in big reads: the download (mode=sink) rate is this much per
     * superloop pass, so a small buffer here caps it regardless of pass rate. */
    char buf[16384];

    if (!test_eth_listening) {
        bridge_close();
        return;
    }
    if (br_port != test_eth_bound_port) {
        struct sockaddr_in a;

        bridge_close();
        br_port = test_eth_bound_port;
        br_listen = socket(AF_INET, SOCK_STREAM, 0);
        memset(&a, 0, sizeof(a));
        a.sin_family = AF_INET;
        a.sin_port = htons(br_port);
        a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        if (br_listen == SOCK_NONE ||
            bind(br_listen, (struct sockaddr *)&a, sizeof(a)) != 0 ||
            listen(br_listen, 1) != 0) {
            printf("SIM  eth bridge: 127.0.0.1:%u is taken, only the played peer answers\r\n",
                   (unsigned)br_port);
            if (br_listen != SOCK_NONE) {
                sock_close(br_listen);
                br_listen = SOCK_NONE;
            }
            return;
        }
        sock_nonblock(br_listen);
    }
    if (br_listen == SOCK_NONE) {
        return;
    }
    if (br_client == SOCK_NONE) {
        sock_t c = accept(br_listen, NULL, NULL);
        if (c == SOCK_NONE) {
            return;
        }
        sock_nonblock(c);
        br_client = c;
        test_eth_disconnect();
        test_eth_on_write = bridge_write;
        test_eth_sndbuf_open = 1;
        (void)test_eth_connect();
    }
    if (!test_eth_has_client()) {
        bridge_drop_client();
        return;
    }
    for (int i = 0; i < 64 && !cut_on[CUT_ETH]; i++) {
        int n = recv(br_client, buf, sizeof(buf), 0);
        if (n > 0) {
            test_eth_feed_bytes(buf, (uint16_t)n);
            continue;
        }
        if (n < 0 && sock_would_block()) {
            break;
        }
        test_eth_disconnect();
        bridge_drop_client();
        break;
    }
}

static void peer_eth(void)
{
    char line[32];
    uint32_t v;

    if (br_client != SOCK_NONE) {
        return;     /* a real client is the peer */
    }
    if (cut_on[CUT_ETH]) {
        test_eth_sent_len = 0u;
        test_eth_sent[0] = '\0';
        return;
    }

    /* Connect once the server is listening; a no-op while one is attached. */
    if (test_eth_listening) {
        /* A cable and a lease, set after MX_LWIP_Init created the interface. */
        test_eth_set_link(1);
        /* Loopback, so a peer of tcp:auto reaches the bridge above. */
        test_eth_set_dhcp_address("127.0.0.1");
        (void)test_eth_connect();
    }
    if (test_eth_sent_len == 0u) {
        return;
    }
    if (last_number(test_eth_sent, test_eth_sent_len, &v)) {
        snprintf(line, sizeof(line), "%lu\n", (unsigned long)v);
        test_eth_feed(line);
    }
    test_eth_sent_len = 0;
    test_eth_sent[0] = '\0';
}

/* The PC at the other end of the CDC pipe, doing what the panel's link
 * responder does: sending back the number the board just sent. */
static void peer_usb(void)
{
    char line[32];
    uint32_t v;

    if (test_usb_sent_len == 0u) {
        return;
    }
    if (cut_on[CUT_USB]) {
        test_usb_sent_len = 0;
        test_usb_sent[0] = '\0';
        return;
    }
    if (last_number(test_usb_sent, test_usb_sent_len, &v)) {
        snprintf(line, sizeof(line), "%lu\n", (unsigned long)v);
        test_usb_feed(line);
    }
    test_usb_sent_len = 0;
    test_usb_sent[0] = '\0';
}

/* ---- what the board is looking at --------------------------------------- */

/* sim.walk: off by default (a fixture holds every input high). */
static int sim_walk;

/* Edges a paired reference board's dout mode=quad sent (simboard/pair.go
 * injects sim.quad), played onto all four input pairs one per pass in the
 * order porttool_dout.c drives them, so the din decoder sees every edge. */
static uint32_t sim_quad_pending;
static uint32_t sim_quad_edge;

static void quad_edge(void)
{
    static const uint8_t ab[4] = { 0x0u, 0x1u, 0x3u, 0x2u };   /* bit1 = A, bit0 = B */
    uint8_t now = ab[++sim_quad_edge % 4u];
    uint8_t bits = 0;
    for (int pair = 0; pair < 4; pair++) {
        if (now & 0x2u) { bits |= (uint8_t)(1u << (2 * pair)); }
        if (now & 0x1u) { bits |= (uint8_t)(1u << (2 * pair + 1)); }
    }
    test_din_bits = bits;
    sim_quad_pending--;
}

/* stdout to the null device and back: what the PC hears while RS232 is out. */
static int saved_stdout = -1;

static void mute_stdout(int on)
{
    fflush(stdout);
#ifdef _WIN32
    if (on && saved_stdout < 0) {
        int nul = _open("NUL", _O_WRONLY | _O_BINARY);
        saved_stdout = _dup(_fileno(stdout));
        _dup2(nul, _fileno(stdout));
        _close(nul);
    } else if (!on && saved_stdout >= 0) {
        _dup2(saved_stdout, _fileno(stdout));
        _close(saved_stdout);
        saved_stdout = -1;
        _setmode(_fileno(stdout), _O_BINARY);
    }
#else
    if (on && saved_stdout < 0) {
        int nul = open("/dev/null", O_WRONLY);
        saved_stdout = dup(fileno(stdout));
        dup2(nul, fileno(stdout));
        close(nul);
    } else if (!on && saved_stdout >= 0) {
        dup2(saved_stdout, fileno(stdout));
        close(saved_stdout);
        saved_stdout = -1;
    }
#endif
}

/* One port's cable out (on) or back in. */
static void cut_set(int p, int on)
{
    cut_on[p] = on;
    switch (p) {
    case CUT_ETH:
        test_eth_link = !on;
        test_eth_set_link(!on);
        break;
    case CUT_USB:
        test_usb_set_state(on ? USBD_STATE_DEFAULT : USBD_STATE_CONFIGURED);
        break;
    case CUT_RS232:
        mute_stdout(on);
        break;
    case CUT_CAN:
        test_can_silent = on;
        break;
    case CUT_KNX:
        test_knx_bus = on ? 1 : 0;
        test_knx_loopback = !on;
        break;
    default:
        break;      /* rs485: its played peer stays silent */
    }
}

static void cut_apply(uint64_t wall)
{
    for (int p = 0; p < CUT_N; p++) {
        if (cut_on[p] && wall >= cut_until[p]) {
            cut_set(p, 0);
            printf("SIM  cut %s over\r\n", cut_name[p]);
        }
    }
}

static void stimulate(uint32_t now_ms)
{
    if (sim_walk) {
        static const uint8_t walk[4] = { 0x16u, 0xA5u, 0x3Cu, 0xFFu };
        test_din_bits = walk[(now_ms / 3000u) % 4u];
    }
    if (sim_quad_pending > 0u) {
        quad_edge();
    }

    peer_rs485();
    bridge_eth();
    peer_eth();
    peer_usb();
}

/* ---- the adapter wiring for pt.run match --------------------------------
 * The PC's adapters on the simulated board (PORTTOOL-FLOW.md C.3.6, automatic
 * adapter matching): two serial adapters and a CANable, whose tokens arrive
 * here as sim.tok and go to whichever terminal sim.wiring puts the adapter on. */

enum { WIRE_NONE, WIRE_RS485, WIRE_CAN };
static const char *const wire_name[3] = { "none", "rs485", "can" };
#define SIM_ADAPTERS 3
static const char *const adapter_name[SIM_ADAPTERS] = { "SIM-A", "SIM-B", "SIM-CAN" };
static int adapter_wire[SIM_ADAPTERS] = { WIRE_RS485, WIRE_NONE, WIRE_CAN };

/* The CAN identifier a token frame arrives on; the firmware takes any. */
#define SIM_TOKEN_CAN_ID 0x5A5u

static int adapter_index(const char *name)
{
    for (int i = 0; i < SIM_ADAPTERS; i++) {
        if (strcmp(name, adapter_name[i]) == 0) {
            return i;
        }
    }
    return -1;
}

/* Quiet on purpose: the PC sends a round every 300 ms. */
static void sim_token(const char *adapter, const char *text)
{
    int i = adapter_index(adapter);
    if (i < 0) {
        return;
    }
    if (adapter_wire[i] == WIRE_RS485 && !cut_on[CUT_RS485]) {
        test_rs485_reply(text);
    } else if (adapter_wire[i] == WIRE_CAN && !cut_on[CUT_CAN]) {
        size_t n = strlen(text);
        test_can_inject(SIM_TOKEN_CAN_ID, (const uint8_t *)text, (uint8_t)(n > 8u ? 8u : n));
    }
}

static void sim_wiring(const char *args)
{
    char name[16], term[8];
    int used = 0;

    while (sscanf(args, " %15[^= ]=%7s%n", name, term, &used) == 2) {
        int i = adapter_index(name);
        for (int w = 0; i >= 0 && w < 3; w++) {
            if (strcmp(term, wire_name[w]) == 0) {
                adapter_wire[i] = w;
            }
        }
        args += used;
    }
    printf("SIM  wiring");
    for (int i = 0; i < SIM_ADAPTERS; i++) {
        printf(" %s=%s", adapter_name[i], wire_name[adapter_wire[i]]);
    }
    printf("\r\n");
}

static int sim_command(const char *line);

/* While pt.run match listens: the tick follows the wall clock and sim.tok
 * lines at the head of the queue are delivered, as bytes reach a board's
 * terminals while its superloop is busy. */
static uint64_t sim_started;

static void match_hook(void)
{
    char line[PORTTOOL_LINE_MAX];

    test_set_tick((uint32_t)(wall_ms() - sim_started) + 1000u);
    for (;;) {
        int got = 0;
        pthread_mutex_lock(&q_lock);
        if (q_tail != q_head && strncmp(q[q_tail], "sim.tok ", 8) == 0) {
            snprintf(line, sizeof(line), "%s", q[q_tail]);
            q_tail = (q_tail + 1) % QDEPTH;
            got = 1;
        }
        pthread_mutex_unlock(&q_lock);
        if (!got) {
            break;
        }
        lines_in++;
        (void)sim_command(line);
    }
    nap_ms(1);
}

/* ---- the sim.* commands -------------------------------------------------
 * Never reach dispatch(): they make this board behave like a broken one.
 * Nothing starting with "sim." exists on a board. */
/* Identity coefficients for the board's own UID: a calibrated board whose
 * readings the calibration does not move. */
static void sim_calib(int written)
{
    static const float identity[8] = { 1.0f, 0.0f, 1.0f, 0.0f, 1.0f, 0.0f, 1.0f, 0.0f };

    if (written) {
        test_calib_write(test_uid_words, identity);
    } else {
        test_calib_erase();
    }
}

static int sim_command(const char *line)
{
    unsigned a = 0, b = 0;

    if (strncmp(line, "sim.", 4) != 0) {
        return 0;
    }

    if (strcmp(line, "sim.help") == 0) {
        printf("SIM  sim.din <hex>      what the digital inputs read, e.g. sim.din 0xFF\r\n"
               "SIM  sim.walk <0|1>     cycle the inputs through four patterns\r\n"
               "SIM  sim.quad <edges>   play quadrature edges onto all four input pairs\r\n"
               "SIM  sim.vdda <mv>      the ADC reference, e.g. sim.vdda 1800 to fail it\r\n"
               "SIM  sim.ain <ch> <mv>  one analog input's reading\r\n"
               "SIM  sim.temp <ch> <mv> one temperature sensor's reading\r\n"
               "SIM  sim.link <0|1>     whether the ethernet PHY sees a cable\r\n"
               "SIM  sim.cal <0|1>      calibration area erased, or written for this UID\r\n"
               "SIM  sim.canloop <0|1>  0: what the CAN sends does not come back to it\r\n"
               "SIM  sim.canrx <id> <hex> a CAN frame arrives, e.g. sim.canrx 123 1122\r\n"
               "SIM  sim.knxbus <0|1|2> the KNX bus: 0 powered, 1 dead, 2 odd\r\n"
               "SIM  sim.knxnoise <pps>  bad KNX frames per second (up to 200)\r\n"
               "SIM  sim.cut <port> <ms> eth|usb|rs232|rs485|can|knx: cable out for ms, then back\r\n"
               "SIM  sim.tok <adapter> <text>  a PC adapter (SIM-A, SIM-B, SIM-CAN) sends text\r\n"
               "SIM  sim.wiring SIM-A=rs485 SIM-B=none SIM-CAN=can  which terminal each adapter is on\r\n"
               "SIM  none of these exist on a board\r\n");
        return 1;
    }
    if (sscanf(line, "sim.din %i", (int *)&a) == 1) {
        test_din_bits = (uint8_t)a;
        sim_quad_pending = 0u;
        sim_quad_edge = 0u;
        printf("SIM  din=0x%02X\r\n", (unsigned)test_din_bits);
        return 1;
    }
    if (sscanf(line, "sim.quad %u", &a) == 1) {
        sim_quad_pending += a;
        printf("SIM  quad +%u edges\r\n", a);
        return 1;
    }
    if (sscanf(line, "sim.walk %u", &a) == 1) {
        sim_walk = (a != 0u);
        printf("SIM  walk=%d\r\n", sim_walk);
        return 1;
    }
    if (sscanf(line, "sim.vdda %u", &a) == 1) {
        test_vdda_mv = a;
        printf("SIM  vdda=%lu\r\n", (unsigned long)test_vdda_mv);
        return 1;
    }
    if (sscanf(line, "sim.ain %u %u", &a, &b) == 2 && a >= 1u && a <= PORT_AIN_COUNT) {
        test_ain_mv[a - 1] = b;
        /* raw against 2.5 V, so readings computed from raw follow it. */
        test_ain_raw[a - 1] = (uint32_t)(((uint64_t)b * 65535u + 1250u) / 2500u);
        printf("SIM  ain%u=%u mV\r\n", a, b);
        return 1;
    }
    if (sscanf(line, "sim.temp %u %u", &a, &b) == 2 && a >= 1u && a <= PORT_TEMP_COUNT) {
        test_temp_mv[a - 1] = b;
        printf("SIM  temp%u=%u mV\r\n", a, b);
        return 1;
    }
    if (sscanf(line, "sim.link %u", &a) == 1) {
        /* Both views of one cable: the PHY (eth.link) and the netif. */
        test_eth_link = (a != 0u);
        test_eth_set_link(a != 0u);
        printf("SIM  link=%u\r\n", a != 0u);
        return 1;
    }
    if (sscanf(line, "sim.canloop %u", &a) == 1) {
        test_can_loopback = (a != 0u);
        printf("SIM  canloop=%u\r\n", a != 0u);
        return 1;
    }
    {
        char hex[40] = "";
        if (sscanf(line, "sim.canrx %x %39s", &a, hex) >= 1) {
            uint8_t d[8];
            uint8_t len = 0;
            for (const char *h = hex; h[0] != '\0' && h[1] != '\0' && len < 8u; h += 2) {
                unsigned v = 0;
                if (sscanf(h, "%2x", &v) != 1) { break; }
                d[len++] = (uint8_t)v;
            }
            test_can_inject(a, d, len);
            printf("SIM  canrx id=0x%03X len=%u\r\n", a, (unsigned)len);
            return 1;
        }
    }
    {
        char name[16] = "";
        if (sscanf(line, "sim.cut %15s %u", name, &a) == 2) {
            for (int p = 0; p < CUT_N; p++) {
                if (strcmp(name, cut_name[p]) == 0) {
                    printf("SIM  cut %s for %u ms\r\n", cut_name[p], a);
                    cut_until[p] = wall_ms() + a;
                    if (!cut_on[p]) {
                        cut_set(p, 1);
                    }
                    return 1;
                }
            }
            printf("SIM  sim.cut takes eth, usb, rs232, rs485, can or knx\r\n");
            return 1;
        }
    }
    {
        char who[16] = "", text[32] = "";
        if (sscanf(line, "sim.tok %15s %31s", who, text) == 2) {
            sim_token(who, text);
            return 1;
        }
    }
    if (strncmp(line, "sim.wiring", 10) == 0) {
        sim_wiring(line + 10);
        return 1;
    }
    /* The KNX bus's own power, apart from the board's (decision 229). */
    if (sscanf(line, "sim.knxbus %u", &a) == 1 && a <= 2u) {
        test_knx_bus = (int)a;
        printf("SIM  knxbus=%u\r\n", a);
        return 1;
    }
    if (sscanf(line, "sim.knxnoise %u", &a) == 1) {
        test_knx_noise_pps = a > 200u ? 200u : a;
        printf("SIM  knxnoise=%u\r\n", (unsigned)test_knx_noise_pps);
        return 1;
    }
    if (sscanf(line, "sim.cal %u", &a) == 1) {
        sim_calib(a != 0u);
        printf("SIM  cal=%u\r\n", a != 0u);
        return 1;
    }

    printf("SIM  no such sim command - try sim.help\r\n");
    return 1;
}

int main(int argc, char **argv)
{
    pthread_t tid;
    char      cmd[PORTTOOL_LINE_MAX];

    (void)argc; (void)argv;

#ifdef _WIN32
    /* The firmware writes "\r\n" itself; text mode would make it "\r\r\n". */
    _setmode(_fileno(stdout), _O_BINARY);
#endif
    /* Line buffered, so each frame goes out when written. */
    setvbuf(stdout, NULL, _IOLBF, 4096);

    /* A good unit, fully wired: a healthy board's values, not the stub
     * defaults T4-01's golden file needs. */
    test_vdda_mv   = 2501u;
    /* Every digital input high, as on a fixture; sim.din changes it. */
    test_din_bits  = 0xFFu;
    test_ain_mv[0] = 2071u;  test_ain_raw[0] = 21850u;
    test_ain_mv[1] = 1240u;  test_ain_raw[1] = 13100u;
    test_temp_mv[0] = 738u;  test_temp_mv[1] = 751u;

    /* An obviously invented UID, so no report is mistaken for a board's. */
    test_uid_words[0] = 0x00FACADEu;
    test_uid_words[1] = 0x00FACADEu;
    test_uid_words[2] = 0x00FACADEu;
    /* The simulated world may swap the board (decision 229): SIM_UID, 24 hex digits. */
    {
        const char *u = getenv("SIM_UID");
        unsigned long w0, w1, w2;
        if (u != NULL && strlen(u) == 24u && sscanf(u, "%8lx%8lx%8lx", &w0, &w1, &w2) == 3) {
            test_uid_words[0] = (uint32_t)w0;
            test_uid_words[1] = (uint32_t)w1;
            test_uid_words[2] = (uint32_t)w2;
        }
    }
    {
        const char *k = getenv("SIM_KNX_BUS");
        if (k != NULL && k[0] >= '0' && k[0] <= '2') { test_knx_bus = k[0] - '0'; }
        k = getenv("SIM_KNX_NOISE");
        if (k != NULL) { test_knx_noise_pps = (uint32_t)strtoul(k, NULL, 10); }
        if (test_knx_noise_pps > 200u) { test_knx_noise_pps = 200u; }
    }

    /* Calibrated, so the PC's "calibration present" path runs by default;
     * sim.cal 0 erases it. */
    sim_calib(1);

#ifdef _WIN32
    {
        WSADATA wsa;
        (void)WSAStartup(MAKEWORD(2, 2), &wsa);
    }
    /* Ask the scheduler for a 1 ms timer: without it Sleep(1) is ~15.6 ms, which
     * pins every eth rate to ~64 passes/s. */
    timeBeginPeriod(1);
#endif

    sim_started = wall_ms();
    test_set_tick(1000u);
    test_rtc_runs = 1;

    if (pthread_create(&tid, NULL, reader, NULL) != 0) {
        fprintf(stderr, "sim board: could not start the reader thread\n");
        return 1;
    }

    /* A log line saying the readings are invented. */
    printf("\r\n=== SIMULATED port tool %s - NOT A BOARD ===\r\n"
           "Every reading is invented by a stub. Use this to wire up the PC\r\n"
           "side; it is not evidence about hardware.\r\n\r\n",
           PORTTOOL_VERSION);
    fflush(stdout);

    test_age_erase();
    test_set_tick((uint32_t)(wall_ms() - sim_started) + 1000u);
    PortAge_Boot(HAL_GetTick());
    PortUsb_Boot();

    for (;;) {
        uint32_t now = (uint32_t)(wall_ms() - sim_started) + 1000u;

        test_set_tick(now);

        /* A pipe has no rate: the switch is modelled, not the bits on a wire. */
        if (input_heard) {
            input_heard = 0;
            line_heard(now);
        }

        /* Every queued command, so a burst is not spread over several ticks. */
        while (next_command(cmd, sizeof(cmd))) {
            /* poll_command() counts this on the board (rs232's rxlines). */
            lines_in++;
            if (!sim_command(cmd)) {
                /* pt.run match listens in real time (match_hook). */
                if (strncmp(cmd, "pt.run match", 12) == 0) {
                    test_tick_hook = match_hook;
                }
                dispatch(cmd);
                test_tick_hook = NULL;
            }
        }

        line_apply(now);
        line_check(now);
        cut_apply(wall_ms());
        tick_sessions(now);
        PortAge_Tick(now);
        stimulate(now);
        PortEth_Poll();

        fflush(stdout);

        if (input_closed) {
            /* The panel closed the pipe. */
            break;
        }
        /* No nap while quadrature edges are queued (one edge per pass) or while
         * an eth transfer is live (the pass rate is then the throughput ceiling,
         * so run flat out); otherwise an idle board naps so it costs no core. */
        if (sim_quad_pending == 0u) {
            nap_ms(eth_transfer_active() ? 0u : 5u);
        }
    }

#ifdef _WIN32
    timeEndPeriod(1);
#endif
    return 0;
}
