// Minimal stand-in for <windows.h> + ViceHook's sdk/inc/main.h, used by tools/build-larp.sh
// to build without the Windows SDK. Declarations copied from ViceHook's main.h (MIT).
#pragma once

typedef unsigned long  DWORD;
typedef unsigned short WORD;
typedef unsigned char  BYTE;
typedef int            BOOL;
typedef void*          LPVOID;
typedef struct HINSTANCE__* HMODULE;
typedef unsigned int   uint32_t;

#define TRUE 1
#define FALSE 0
#define WINAPI __stdcall
#define VK_F6 0x75
#define DLL_PROCESS_ATTACH 1
#define DLL_PROCESS_DETACH 0

#define VH_API extern "C" __declspec(dllimport)

typedef void (*KeyboardHandler)(DWORD key, WORD repeats, BYTE scanCode, BOOL isExtended,
                                BOOL isWithAlt, BOOL wasDownBefore, BOOL isUpNow);

VH_API void scriptRegister(HMODULE module, void (*main)());
VH_API void scriptUnregister(HMODULE module);
VH_API void scriptWait(DWORD ms);
#define WAIT(ms) scriptWait(ms)
VH_API void keyboardHandlerRegister(KeyboardHandler handler);
VH_API void keyboardHandlerUnregister(KeyboardHandler handler);
VH_API void drawRect(float x, float y, float w, float h, uint32_t rgba);
VH_API void drawText(const char* utf8, float x, float y, float size, uint32_t rgba, int align);
VH_API void showNotification(const char* utf8);
