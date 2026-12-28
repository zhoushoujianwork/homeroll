//go:build windows

package connector

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const cryptProtectUIForbidden = 0x1

type dpapiDataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	modCrypt32             = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	modDPAPIKernel32       = syscall.NewLazyDLL("kernel32.dll")
	procDPAPILocalFree     = modDPAPIKernel32.NewProc("LocalFree")
)

func defaultPlatformS3Backend() string {
	return S3BackendWindowsDPAPI
}

func defaultWindowsS3DPAPIPath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".", ".homeroll", "credentials", "s3_oss.dpapi")
	}
	return filepath.Join(home, ".homeroll", "credentials", "s3_oss.dpapi")
}

func dpapiProtect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty payload")
	}
	inBlob := dpapiDataBlob{
		cbData: uint32(len(plain)),
		pbData: &plain[0],
	}
	var outBlob dpapiDataBlob
	r1, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(plain)
	if r1 == 0 {
		return nil, fmt.Errorf("CryptProtectData failed: %w", err)
	}
	defer procDPAPILocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	out := make([]byte, outBlob.cbData)
	if outBlob.cbData > 0 && outBlob.pbData != nil {
		copy(out, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	}
	return out, nil
}

func dpapiUnprotect(cipherBytes []byte) ([]byte, error) {
	if len(cipherBytes) == 0 {
		return nil, errors.New("empty encrypted payload")
	}
	inBlob := dpapiDataBlob{
		cbData: uint32(len(cipherBytes)),
		pbData: &cipherBytes[0],
	}
	var outBlob dpapiDataBlob
	r1, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(cipherBytes)
	if r1 == 0 {
		return nil, fmt.Errorf("CryptUnprotectData failed: %w", err)
	}
	defer procDPAPILocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	out := make([]byte, outBlob.cbData)
	if outBlob.cbData > 0 && outBlob.pbData != nil {
		copy(out, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	}
	return out, nil
}

func savePlatformS3Secret(data []byte) (string, error) {
	if protected, err := dpapiProtect(data); err == nil {
		if wErr := writeS3SecretFile(defaultWindowsS3DPAPIPath(), protected); wErr == nil {
			_ = deleteSecretFile(defaultS3SecretFilePath())
			return S3BackendWindowsDPAPI, nil
		}
	}
	if err := writeS3SecretFile(defaultS3SecretFilePath(), data); err != nil {
		return "", err
	}
	return S3BackendFile0600, nil
}

func loadPlatformS3Secret() ([]byte, bool, string, error) {
	if raw, ok, err := readSecretFile(defaultWindowsS3DPAPIPath()); err == nil && ok {
		plain, uErr := dpapiUnprotect(raw)
		if uErr != nil {
			return nil, false, S3BackendWindowsDPAPI, uErr
		}
		return plain, true, S3BackendWindowsDPAPI, nil
	}
	raw, ok, err := readSecretFile(defaultS3SecretFilePath())
	if ok {
		return raw, true, S3BackendFile0600, err
	}
	return nil, false, S3BackendWindowsDPAPI, err
}

func deletePlatformS3Secret() error {
	err1 := deleteSecretFile(defaultWindowsS3DPAPIPath())
	err2 := deleteSecretFile(defaultS3SecretFilePath())
	if err1 != nil {
		return err1
	}
	return err2
}
