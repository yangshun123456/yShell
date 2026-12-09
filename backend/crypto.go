package backend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	cipherPrefix    = "v1:"
	keychainService = "com.yoyong.ssh.masterkey"
	keychainAccount = "master"
)

type SecretBox struct {
	mu      sync.Mutex
	key     []byte
	dataDir string
	memOnly bool
}

func NewSecretBox(dataDir string) *SecretBox {
	return &SecretBox{dataDir: dataDir}
}

func NewMemorySecretBox() *SecretBox {
	key := make([]byte, 32)
	_, _ = io.ReadFull(rand.Reader, key)
	return &SecretBox{key: key, memOnly: true}
}

func (sb *SecretBox) ensureKey() ([]byte, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if len(sb.key) == 32 {
		return sb.key, nil
	}
	if sb.memOnly {
		return nil, errors.New("系统凭据加密不可用")
	}

	if runtime.GOOS == "darwin" {
		if key, err := readKeychainMasterKey(); err == nil && len(key) == 32 {
			sb.key = key
			return sb.key, nil
		}
		key := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, fmt.Errorf("生成主密钥失败: %w", err)
		}
		if err := writeKeychainMasterKey(key); err == nil {
			sb.key = key
			return sb.key, nil
		}
	}

	// Fallback keyfile with 0600 permissions inside app data dir.
	if sb.dataDir == "" {
		return nil, errors.New("系统凭据加密不可用")
	}
	keyPath := filepath.Join(sb.dataDir, ".masterkey")
	if raw, err := os.ReadFile(keyPath); err == nil {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err == nil && len(decoded) == 32 {
			sb.key = decoded
			return sb.key, nil
		}
	}
	if err := os.MkdirAll(sb.dataDir, 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(keyPath, []byte(encoded), 0o600); err != nil {
		return nil, err
	}
	sb.key = key
	return sb.key, nil
}

func readKeychainMasterKey() ([]byte, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", keychainService, "-a", keychainAccount, "-w")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || len(raw) != 32 {
		return nil, errors.New("invalid keychain master key")
	}
	return raw, nil
}

func writeKeychainMasterKey(key []byte) error {
	encoded := base64.StdEncoding.EncodeToString(key)
	cmd := exec.Command("/usr/bin/security", "add-generic-password", "-U", "-s", keychainService, "-a", keychainAccount, "-w", encoded)
	return cmd.Run()
}

func (sb *SecretBox) Seal(plaintext string) (string, error) {
	key, err := sb.ensureKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return cipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (sb *SecretBox) Open(ciphertext, recoveryMessage string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	fail := func(cause error) (string, error) {
		if recoveryMessage != "" {
			return "", errors.New(recoveryMessage)
		}
		return "", cause
	}
	if !strings.HasPrefix(ciphertext, cipherPrefix) {
		return fail(errors.New("密文格式不兼容"))
	}
	key, err := sb.ensureKey()
	if err != nil {
		return fail(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, cipherPrefix))
	if err != nil {
		return fail(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return fail(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fail(err)
	}
	if len(raw) < gcm.NonceSize() {
		return fail(errors.New("密文长度无效"))
	}
	nonce, payload := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return fail(err)
	}
	return string(plain), nil
}
