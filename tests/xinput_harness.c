/*
 * Test harness: the XInput DLL code built natively (-DCP_POSIX) and driven by
 * commands on stdin, one per line. Every command prints one JSON line.
 *
 *   state N | stateex N | caps N | battery N T | vibrate N L R | enable 0|1
 *   key N (255 = any user) | quit
 */
#include "../wine/haptipad_xinput.c"

int main(void)
{
    char line[256];
    setvbuf(stdout, NULL, _IOLBF, 0);
    while (fgets(line, sizeof line, stdin)) {
        char cmd[32];
        unsigned a = 0, b = 0, c = 0;
        if (sscanf(line, "%31s %u %u %u", cmd, &a, &b, &c) < 1) continue;
        if (!strcmp(cmd, "state") || !strcmp(cmd, "stateex")) {
            CP_STATE st;
            DWORD rc;
            memset(&st, 0, sizeof st);
            rc = strcmp(cmd, "state") ? XInputGetStateEx(a, &st) : XInputGetState(a, &st);
            printf("{\"rc\":%u,\"packet\":%u,\"buttons\":%u,\"lt\":%u,\"rt\":%u,"
                   "\"lx\":%d,\"ly\":%d,\"rx\":%d,\"ry\":%d}\n",
                   (unsigned)rc, (unsigned)st.dwPacketNumber, st.Gamepad.wButtons, st.Gamepad.bLeftTrigger,
                   st.Gamepad.bRightTrigger, st.Gamepad.sThumbLX, st.Gamepad.sThumbLY, st.Gamepad.sThumbRX,
                   st.Gamepad.sThumbRY);
        } else if (!strcmp(cmd, "caps")) {
            CP_CAPABILITIES_EX cx;
            DWORD rc = XInputGetCapabilitiesEx(1, a, 0, &cx);
            printf("{\"rc\":%u,\"type\":%u,\"subtype\":%u,\"buttons\":%u,\"vid\":%u,\"pid\":%u}\n",
                   (unsigned)rc, cx.Capabilities.Type, cx.Capabilities.SubType,
                   cx.Capabilities.Gamepad.wButtons, cx.VendorId, cx.ProductId);
        } else if (!strcmp(cmd, "battery")) {
            CP_BATTERY bi;
            DWORD rc;
            memset(&bi, 0, sizeof bi);
            rc = XInputGetBatteryInformation(a, (BYTE)b, &bi);
            printf("{\"rc\":%u,\"type\":%u,\"level\":%u}\n", (unsigned)rc, bi.BatteryType, bi.BatteryLevel);
        } else if (!strcmp(cmd, "vibrate")) {
            CP_VIBRATION v;
            v.wLeftMotorSpeed = (WORD)b;
            v.wRightMotorSpeed = (WORD)c;
            printf("{\"rc\":%u}\n", (unsigned)XInputSetState(a, &v));
        } else if (!strcmp(cmd, "enable")) {
            XInputEnable(a ? 1 : 0);
            printf("{\"rc\":0}\n");
        } else if (!strcmp(cmd, "key")) {
            CP_KEYSTROKE k;
            DWORD rc;
            memset(&k, 0, sizeof k);
            rc = XInputGetKeystroke(a, 0, &k);
            printf("{\"rc\":%u,\"vk\":%u,\"flags\":%u,\"user\":%u}\n", (unsigned)rc, k.VirtualKey, k.Flags,
                   k.UserIndex);
        } else if (!strcmp(cmd, "quit")) {
            break;
        } else {
            printf("{\"error\":\"unknown command\"}\n");
        }
    }
    return 0;
}
