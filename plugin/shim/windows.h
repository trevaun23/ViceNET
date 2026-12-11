// Minimal <windows.h> stand-in: only what ViceNet.asi and the ViceHook SDK use.
// The plugin is built with clang + lld-link and no Windows SDK or C runtime; the
// import libraries come from the .def files in plugin/defs.
#pragma once
#include <stdint.h>
#include <stddef.h>

typedef unsigned long  DWORD;
typedef unsigned short WORD;
typedef unsigned char  BYTE;
typedef int            BOOL;
typedef unsigned int   UINT;
typedef long           LONG;
typedef void*          HANDLE;
typedef void*          LPVOID;
typedef const void*    LPCVOID;
typedef struct HINSTANCE__* HMODULE;
typedef HMODULE        HINSTANCE;
typedef const char*    LPCSTR;
typedef char*          LPSTR;
typedef wchar_t        WCHAR;
typedef uint64_t       SIZE_T;

#ifndef TRUE
#define TRUE 1
#define FALSE 0
#endif
#define WINAPI __stdcall
#define INVALID_HANDLE_VALUE ((HANDLE)(intptr_t)-1)

#define DLL_PROCESS_DETACH 0
#define DLL_PROCESS_ATTACH 1

#define GENERIC_READ  0x80000000UL
#define GENERIC_WRITE 0x40000000UL
#define OPEN_EXISTING 3
#define CREATE_NO_WINDOW 0x08000000
#define DETACHED_PROCESS 0x00000008
#define CREATE_NEW_PROCESS_GROUP 0x00000200
#define INVALID_FILE_ATTRIBUTES ((DWORD)-1)
#define MEM_COMMIT 0x1000
#define PAGE_NOACCESS 0x01
#define PAGE_GUARD 0x100

#define VK_BACK 0x08
#define VK_TAB 0x09
#define VK_RETURN 0x0D
#define VK_SHIFT 0x10
#define VK_ESCAPE 0x1B
#define VK_LEFT 0x25
#define VK_UP 0x26
#define VK_RIGHT 0x27
#define VK_DOWN 0x28
#define VK_F3 0x72
#define VK_F4 0x73

typedef struct _MEMORY_BASIC_INFORMATION {
    void* BaseAddress; void* AllocationBase; DWORD AllocationProtect; WORD PartitionId;
    SIZE_T RegionSize; DWORD State; DWORD Protect; DWORD Type;
} MEMORY_BASIC_INFORMATION;

typedef struct _STARTUPINFOA {
    DWORD cb; LPSTR lpReserved; LPSTR lpDesktop; LPSTR lpTitle;
    DWORD dwX, dwY, dwXSize, dwYSize, dwXCountChars, dwYCountChars, dwFillAttribute, dwFlags;
    WORD wShowWindow, cbReserved2; BYTE* lpReserved2;
    HANDLE hStdInput, hStdOutput, hStdError;
} STARTUPINFOA;

typedef struct _PROCESS_INFORMATION {
    HANDLE hProcess; HANDLE hThread; DWORD dwProcessId; DWORD dwThreadId;
} PROCESS_INFORMATION;

#define WINIMPORT extern "C" __declspec(dllimport)
// kernel32
WINIMPORT HANDLE WINAPI CreateFileA(LPCSTR, DWORD, DWORD, void*, DWORD, DWORD, HANDLE);
WINIMPORT BOOL   WINAPI ReadFile(HANDLE, void*, DWORD, DWORD*, void*);
WINIMPORT BOOL   WINAPI WriteFile(HANDLE, const void*, DWORD, DWORD*, void*);
WINIMPORT BOOL   WINAPI SetNamedPipeHandleState(HANDLE, DWORD*, DWORD*, DWORD*);
WINIMPORT DWORD  WINAPI GetLastError(void);
WINIMPORT BOOL   WINAPI CloseHandle(HANDLE);
WINIMPORT HANDLE WINAPI CreateFileMappingA(HANDLE, void*, DWORD, DWORD, DWORD, LPCSTR);
WINIMPORT void*  WINAPI MapViewOfFile(HANDLE, DWORD, DWORD, DWORD, size_t);
WINIMPORT BOOL   WINAPI PeekNamedPipe(HANDLE, void*, DWORD, DWORD*, DWORD*, DWORD*);
WINIMPORT DWORD  WINAPI GetModuleFileNameA(HMODULE, LPSTR, DWORD);
WINIMPORT HMODULE WINAPI GetModuleHandleA(LPCSTR);
WINIMPORT HMODULE WINAPI LoadLibraryA(const char*);
WINIMPORT void*   WINAPI GetProcAddress(HMODULE, LPCSTR);
WINIMPORT DWORD  WINAPI GetFileAttributesA(LPCSTR);
WINIMPORT BOOL   WINAPI CreateProcessA(LPCSTR, LPSTR, void*, void*, BOOL, DWORD, void*, LPCSTR, STARTUPINFOA*, PROCESS_INFORMATION*);
WINIMPORT DWORD  WINAPI GetCurrentProcessId(void);
WINIMPORT uint64_t WINAPI GetTickCount64(void);
extern "C" unsigned long long __readgsqword(unsigned long);
WINIMPORT SIZE_T WINAPI VirtualQuery(LPCVOID, MEMORY_BASIC_INFORMATION*, SIZE_T);
WINIMPORT BOOL   WINAPI DisableThreadLibraryCalls(HMODULE);

// 1.15 (VISE): keyboard hook thread
typedef __INTPTR_TYPE__ intptr_t_;
typedef struct { DWORD vkCode; DWORD scanCode; DWORD flags; DWORD time; uint64_t dwExtraInfo; } KBDLLHOOKSTRUCT;
typedef struct { void* hwnd; UINT message; uint64_t wParam; int64_t lParam; DWORD time; LONG ptx, pty; DWORD lPrivate; } MSG;
typedef intptr_t_ (WINAPI *HOOKPROC_)(int, uintptr_t, intptr_t_);
typedef DWORD (WINAPI *THREADPROC_)(LPVOID);
WINIMPORT void* WINAPI SetWindowsHookExW(int, HOOKPROC_, HMODULE, DWORD);
WINIMPORT intptr_t_ WINAPI CallNextHookEx(void*, int, uintptr_t, intptr_t_);
WINIMPORT BOOL WINAPI UnhookWindowsHookEx(void*);
WINIMPORT BOOL WINAPI GetMessageW(MSG*, void*, UINT, UINT);
WINIMPORT BOOL WINAPI PostThreadMessageW(DWORD, UINT, uint64_t, int64_t);
WINIMPORT HANDLE WINAPI CreateThread(void*, SIZE_T, THREADPROC_, LPVOID, DWORD, DWORD*);
WINIMPORT DWORD WINAPI GetCurrentThreadId(void);
// user32
typedef struct { WORD wVk; WORD wScan; DWORD dwFlags; DWORD time; uint64_t dwExtraInfo; } KEYBDINPUT_;
typedef struct { DWORD type; DWORD _pad; union { KEYBDINPUT_ ki; uint8_t _u[32]; }; } INPUT_;
WINIMPORT UINT   WINAPI SendInput(UINT, INPUT_*, int);
WINIMPORT UINT   WINAPI MapVirtualKeyA(UINT, UINT);
WINIMPORT unsigned char WINAPI TryAcquireSRWLockShared(void*);
WINIMPORT void   WINAPI ReleaseSRWLockShared(void*);
WINIMPORT BOOL   WINAPI GetKeyboardState(BYTE*);
WINIMPORT int    WINAPI ToUnicode(UINT, UINT, const BYTE*, WCHAR*, int, UINT);
WINIMPORT short  WINAPI GetAsyncKeyState(int);
WINIMPORT short  WINAPI GetKeyState(int);
WINIMPORT void*  WINAPI GetForegroundWindow(void);
WINIMPORT DWORD  WINAPI GetWindowThreadProcessId(void*, DWORD*);
