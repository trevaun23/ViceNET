// HelloMenu - minimal ViceHook plugin.
// Press F6 to show/hide a small "Hello world" menu.

#ifdef HELLOMENU_NO_WINSDK
#include "vicehook_min.h"   // tools/: the few ViceHook declarations this mod uses, no Windows SDK needed
#else
#include <windows.h>
#include "main.h"           // ViceHook SDK (sdk/inc)
#endif

// Written by the keyboard handler, read by the script loop.
static volatile bool g_menuOpen = false;

// Same signature as Script Hook V's KeyboardHandler. Only flips a flag.
static void OnKeyboard(DWORD key, WORD repeats, BYTE scanCode, BOOL isExtended,
                       BOOL isWithAlt, BOOL wasDownBefore, BOOL isUpNow)
{
    // React once per key press (ignore auto-repeat and key-up).
    if (key == VK_F6 && !wasDownBefore && !isUpNow)
        g_menuOpen = !g_menuOpen;
}

static void DrawMenu()
{
    // Coordinates are 0..1 of the window, colours are 0xRRGGBBAA.
    const float x = 0.40f, y = 0.30f, w = 0.20f;

    drawRect(x, y,          w, 0.045f, 0x1E6FD9F0);  // header bar
    drawRect(x, y + 0.045f, w, 0.060f, 0x101418E0);  // body

    // align: 0 left, 1 centre, 2 right
    drawText("HelloMenu",   x + w / 2, y + 0.010f, 0.022f, 0xFFFFFFFF, 1);
    drawText("Hello world", x + w / 2, y + 0.062f, 0.020f, 0xFFFFFFFF, 1);
}

static void ScriptMain()
{
    showNotification("HelloMenu ready - press F6");
    while (true)
    {
        if (g_menuOpen)
            DrawMenu();   // the overlay is cleared each frame, so redraw every frame
        WAIT(0);
    }
}

extern "C" BOOL WINAPI DllMain(HMODULE module, DWORD reason, LPVOID)
{
    if (reason == DLL_PROCESS_ATTACH)
    {
        scriptRegister(module, ScriptMain);
        keyboardHandlerRegister(OnKeyboard);
    }
    else if (reason == DLL_PROCESS_DETACH)
    {
        keyboardHandlerUnregister(OnKeyboard);
        scriptUnregister(module);
    }
    return TRUE;
}
