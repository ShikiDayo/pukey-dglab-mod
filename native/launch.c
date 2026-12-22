// Loaded by Lua's package.loadlib. No dependency on an exported Lua ABI:
// neither entry point reads or writes the Lua stack.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <bcrypt.h>
#include <wchar.h>

static HMODULE self;
static HANDLE child, writer;
static BYTE pairing[32]; // independent 128-bit V3 and V4 URL identities
static BOOL generated;
static SRWLOCK lock = SRWLOCK_INIT;

BOOL WINAPI DllMain(HINSTANCE dll, DWORD reason, LPVOID reserved) {
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) self = dll;
    if (reason == DLL_PROCESS_DETACH) {
        if (writer) CloseHandle(writer);
        if (child) CloseHandle(child);
        SecureZeroMemory(pairing, sizeof(pairing));
    }
    return TRUE;
}

static HANDLE launch(void) {
    WCHAR path[32768], cmd[96];
    const WCHAR file[] = L"RefluxBridge.exe";
    DWORD len = GetModuleFileNameW(self, path, ARRAYSIZE(path));
    if (!len || len >= ARRAYSIZE(path)) return NULL;
    WCHAR *name = wcsrchr(path, L'\\');
    if (!name || (name + 1 - path) + ARRAYSIZE(file) > ARRAYSIZE(path)) return NULL;
    memcpy(name + 1, file, sizeof(file));
    if (!generated) {
        if (BCryptGenRandom(NULL, pairing, sizeof(pairing), BCRYPT_USE_SYSTEM_PREFERRED_RNG) != 0)
            return NULL;
        generated = TRUE;
    }

    // Only the read handle is inherited. Never put the secret in a command
    // line, environment, mailbox or file. EOF also retires a prior mod run.
    HANDLE reader, sink;
    if (!CreatePipe(&reader, &sink, NULL, 0)) return NULL;
    STARTUPINFOEXW si = { .StartupInfo.cb = sizeof(si) };
    PROCESS_INFORMATION pi = {0};
    SIZE_T size = 0;
    DWORD written;
    InitializeProcThreadAttributeList(NULL, 1, 0, &size);
    si.lpAttributeList = HeapAlloc(GetProcessHeap(), 0, size);
    if (!si.lpAttributeList) goto done;
    if (InitializeProcThreadAttributeList(si.lpAttributeList, 1, 0, &size)) {
        swprintf(cmd, ARRAYSIZE(cmd), L"RefluxBridge.exe --parent %lu --pipe %llu",
                 GetCurrentProcessId(), (unsigned long long)(ULONG_PTR)reader);
        if (SetHandleInformation(reader, HANDLE_FLAG_INHERIT, HANDLE_FLAG_INHERIT) &&
            UpdateProcThreadAttribute(si.lpAttributeList, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
                                      &reader, sizeof(reader), NULL, NULL) &&
            WriteFile(sink, pairing, sizeof(pairing), &written, NULL) && written == sizeof(pairing) &&
            CreateProcessW(path, cmd, NULL, NULL, TRUE, CREATE_NO_WINDOW | EXTENDED_STARTUPINFO_PRESENT,
                           NULL, NULL, &si.StartupInfo, &pi)) {
            CloseHandle(pi.hThread);
            writer = sink;
        }
        DeleteProcThreadAttributeList(si.lpAttributeList);
    }
    HeapFree(GetProcessHeap(), 0, si.lpAttributeList);
done:
    CloseHandle(reader);
    if (!pi.hProcess) CloseHandle(sink);
    return pi.hProcess;
}

struct lua_State;
// Called once by Link.new, including Lua reloads in a still-running game.
__declspec(dllexport) int reflux_begin(struct lua_State *unused) {
    (void)unused;
    AcquireSRWLockExclusive(&lock);
    if (writer) CloseHandle(writer);
    if (child) CloseHandle(child);
    writer = child = NULL;
    generated = FALSE;
    SecureZeroMemory(pairing, sizeof(pairing));
    ReleaseSRWLockExclusive(&lock);
    return 0;
}

__declspec(dllexport) int reflux_launch(struct lua_State *unused) {
    (void)unused;
    AcquireSRWLockExclusive(&lock);
    if (child && WaitForSingleObject(child, 0) == WAIT_OBJECT_0) {
        CloseHandle(child);
        CloseHandle(writer);
        child = writer = NULL;
    }
    if (!child) child = launch();
    ReleaseSRWLockExclusive(&lock);
    return 0;
}
