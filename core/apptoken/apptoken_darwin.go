//go:build darwin

package apptoken

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>

static CFStringRef jbStr(const char *s) {
	return CFStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8);
}

// jbQuery — запрос к элементу: generic password этой службы и учётной записи, без синхронизации
// с iCloud (kSecAttrSynchronizable = false: такой элемент живёт только в связке ключей этого Mac).
static CFMutableDictionaryRef jbQuery(const char *service, const char *account) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef s = jbStr(service), a = jbStr(account);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, s);
	CFDictionarySetValue(q, kSecAttrAccount, a);
	CFDictionarySetValue(q, kSecAttrSynchronizable, kCFBooleanFalse);
	// Без системных окон: запертая связка ключей (или запрос доступа) — ошибка сразу, а не окно,
	// которое держит первый экран приложения (автозапуск) или ждёт ответа невидимо.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	CFDictionarySetValue(q, kSecUseAuthenticationUI, kSecUseAuthenticationUIFail);
#pragma clang diagnostic pop
	CFRelease(s);
	CFRelease(a);
	return q;
}

// jbSet — записать: сначала заменить данные существующего элемента (SecItemUpdate), и только если его
// нет — создать. Прежний токен не стирается до записи нового: сбой записи его не теряет.
static OSStatus jbSet(const char *service, const char *account, const void *data, long n) {
	CFMutableDictionaryRef q = jbQuery(service, account);
	CFDataRef d = CFDataCreate(kCFAllocatorDefault, data, n);
	CFMutableDictionaryRef upd = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFDictionarySetValue(upd, kSecValueData, d);
	OSStatus st = SecItemUpdate(q, upd);
	CFRelease(upd);
	if (st == errSecItemNotFound) {
		CFStringRef label = jbStr("JetBox");
		CFDictionarySetValue(q, kSecValueData, d);
		CFDictionarySetValue(q, kSecAttrLabel, label);
		// «Только этот Mac» для связки с защитой данных; файловая login keychain его не применяет
		// (docs/ACCOUNT-LOGIN.md), в iCloud не синхронизируется в обоих случаях.
		CFDictionarySetValue(q, kSecAttrAccessible, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly);
		st = SecItemAdd(q, NULL);
		CFRelease(label);
	}
	CFRelease(d);
	CFRelease(q);
	return st;
}

// jbCopy — данные элемента; *out освобождает вызывающий (free).
static OSStatus jbCopy(const char *service, const char *account, void **out, long *n) {
	CFMutableDictionaryRef q = jbQuery(service, account);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFTypeRef res = NULL;
	OSStatus st = SecItemCopyMatching(q, &res);
	CFRelease(q);
	*out = NULL;
	*n = 0;
	if (st != errSecSuccess) {
		return st;
	}
	if (res == NULL || CFGetTypeID(res) != CFDataGetTypeID()) {
		if (res != NULL) CFRelease(res);
		return errSecDecode;
	}
	CFIndex len = CFDataGetLength((CFDataRef)res);
	*out = malloc(len > 0 ? len : 1);
	CFDataGetBytes((CFDataRef)res, CFRangeMake(0, len), *out);
	*n = len;
	CFRelease(res);
	return st;
}

static OSStatus jbDelete(const char *service, const char *account) {
	CFMutableDictionaryRef q = jbQuery(service, account);
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}

// jbMessage — текст ошибки Security (освобождает вызывающий).
static char *jbMessage(OSStatus st) {
	CFStringRef m = SecCopyErrorMessageString(st, NULL);
	if (m == NULL) return NULL;
	CFIndex max = CFStringGetMaximumSizeForEncoding(CFStringGetLength(m), kCFStringEncodingUTF8) + 1;
	char *buf = malloc(max);
	if (!CFStringGetCString(m, buf, max, kCFStringEncodingUTF8)) buf[0] = 0;
	CFRelease(m);
	return buf;
}
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"
)

// macOS — токен в связке ключей входа пользователя (login keychain): generic password службы
// KeychainService, учётная запись KeychainAccount, без синхронизации с iCloud. Файловая login keychain
// переезжает вместе с учётной записью (Ассистент миграции, Time Machine) — см. docs/ACCOUNT-LOGIN.md.
// Доступ к секрету — приложению, которое его записало (подпись Developer ID); другая программа
// получит запрос macOS. Удаление JetBox (packaging/macos/uninstall.sh) стирает элемент.
const (
	KeychainService = "net.jet-net.jetbox.app-token"
	KeychainAccount = "app_token"
)

// New — хранилище в Keychain (dir не используется: каталог настроек для токена на Mac не нужен).
func New(string) Store { return &keychain{service: KeychainService, account: KeychainAccount} }

// Dir — каталог настроек JetBox (на macOS для токена не используется).
func Dir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "JetBox")
}

type keychain struct{ service, account string }

func (k *keychain) cstr() (*C.char, *C.char, func()) {
	s, a := C.CString(k.service), C.CString(k.account)
	return s, a, func() { C.free(unsafe.Pointer(s)); C.free(unsafe.Pointer(a)) }
}

func (k *keychain) Load() (string, bool, error) {
	s, a, free := k.cstr()
	defer free()
	var out unsafe.Pointer
	var n C.long
	st := C.jbCopy(s, a, &out, &n)
	if out != nil {
		defer C.free(out)
	}
	switch st {
	case C.errSecSuccess:
		if n == 0 {
			return "", false, nil
		}
		return C.GoStringN((*C.char)(out), C.int(n)), true, nil
	case C.errSecItemNotFound:
		return "", false, nil
	}
	return "", false, keychainError("прочитать", st)
}

func (k *keychain) Save(token string) error {
	if token == "" {
		return k.Clear()
	}
	s, a, free := k.cstr()
	defer free()
	data := C.CBytes([]byte(token))
	defer C.free(data)
	if st := C.jbSet(s, a, data, C.long(len(token))); st != C.errSecSuccess {
		return keychainError("записать", st)
	}
	return nil
}

func (k *keychain) Clear() error {
	s, a, free := k.cstr()
	defer free()
	switch st := C.jbDelete(s, a); st {
	case C.errSecSuccess, C.errSecItemNotFound:
		return nil
	default:
		return keychainError("стереть", st)
	}
}

// keychainError — ошибка Security с её текстом (токен в текст не попадает).
func keychainError(op string, st C.OSStatus) error {
	msg := ""
	if m := C.jbMessage(st); m != nil {
		msg = C.GoString(m)
		C.free(unsafe.Pointer(m))
	}
	return fmt.Errorf("apptoken: Keychain — не удалось %s токен: %d %s", op, int(st), msg)
}
