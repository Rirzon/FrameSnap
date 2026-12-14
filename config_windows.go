package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

type blob struct {
	Size uint32
	Data *byte
}

func protect(b []byte, decrypt bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, nil
	}
	in := blob{uint32(len(b)), &b[0]}
	var out blob
	crypt := syscall.NewLazyDLL("crypt32.dll")
	var r uintptr
	var e error
	if decrypt {
		r, _, e = crypt.NewProc("CryptUnprotectData").Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	} else {
		r, _, e = crypt.NewProc("CryptProtectData").Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	}
	if r == 0 {
		return nil, e
	}
	defer kernel.NewProc("LocalFree").Call(uintptr(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, int(out.Size))...), nil
}
func pathConfig() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "FrameSnap", "settings.json")
}
func load() (settings, string, error) {
	s := settings{Host: "127.0.0.1", Port: 4455}
	b, e := os.ReadFile(pathConfig())
	if os.IsNotExist(e) {
		old, er := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "GameScreenshot", "settings.json"))
		if er != nil {
			return s, "", nil
		}
		var legacy struct {
			Port                      int
			Source, PasswordProtected string
		}
		if er = json.Unmarshal(trimBOM(old), &legacy); er != nil {
			return s, "", nil
		}
		s.Port = legacy.Port
		s.Source = legacy.Source
		if legacy.PasswordProtected == "" {
			return s, "", nil
		}
		cipher, er := hex.DecodeString(legacy.PasswordProtected)
		if er != nil {
			return s, "", nil
		}
		plain, er := protect(cipher, true)
		if er != nil {
			return s, "", nil
		}
		if len(plain)%2 != 0 {
			return s, "", nil
		}
		u := make([]uint16, len(plain)/2)
		for i := range u {
			u[i] = uint16(plain[2*i]) | uint16(plain[2*i+1])<<8
		}
		return s, string(utf16.Decode(u)), nil
	}
	if e != nil {
		return s, "", e
	}
	if e = json.Unmarshal(trimBOM(b), &s); e != nil {
		return s, "", e
	}
	pw, e := protect(s.Protected, true)
	return s, string(pw), e
}
func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf {
		return b[3:]
	}
	return b
}
func save(s settings, password string) error {
	if os.Getenv("LOCALAPPDATA") == "" {
		return errors.New("Local application data is unavailable.")
	}
	p, e := protect([]byte(password), false)
	if e != nil {
		return e
	}
	s.Protected = p
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	f := pathConfig()
	if e = os.MkdirAll(filepath.Dir(f), 0700); e != nil {
		return e
	}
	t, e := os.CreateTemp(filepath.Dir(f), "settings-")
	if e != nil {
		return e
	}
	name := t.Name()
	defer os.Remove(name)
	_, e = t.Write(b)
	ce := t.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(name, f)
}
