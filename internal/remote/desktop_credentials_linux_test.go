package remote

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLinuxDesktopLoginReadOnly(t *testing.T) {
	// Known Chromium basic-store key: PBKDF2-SHA1(peanuts, saltysalt, 1).
	key, _ := hex.DecodeString("fd621fe5a2b402539dfa147ca9272778")
	plain := []byte(`{"id":"linux-user","token":"synthetic-token","login_source":"qodercn","expireTime":"4102444800000"}`)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	sealed := make([]byte, 3+len(padded))
	copy(sealed, "v10")
	block, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte(" "), 16)).CryptBlocks(sealed[3:], padded)
	decoded, err := decryptLinuxDesktopSecret(sealed, []byte("peanuts"))
	if err != nil || !bytes.Equal(decoded, plain) {
		t.Fatalf("known key roundtrip: %v", err)
	}
	if _, err := decryptLinuxDesktopSecret(sealed, []byte("wrong")); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := decryptLinuxDesktopSecret(sealed[:10], []byte("peanuts")); err == nil {
		t.Fatal("truncated ciphertext accepted")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "auth.v1.dat"), sealed, 0600); err != nil {
		t.Fatal(err)
	}
	workbenchPlain, workbenchSupported, workbenchErr := readWorkbenchUser(root)
	if workbenchErr != nil || !workbenchSupported || !bytes.Equal(workbenchPlain, plain) {
		t.Fatalf("workbench basic-store login: %v", workbenchErr)
	}
	db := filepath.Join(root, "User", "globalStorage", "state.vscdb")
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	// Electron Buffer JSON uses a numeric array, not base64.
	var numbers []int
	for _, b := range sealed {
		numbers = append(numbers, int(b))
	}
	data, _ := json.Marshal(map[string]any{"data": numbers})
	script := `import sqlite3,sys
db=sqlite3.connect(sys.argv[1])
db.execute('CREATE TABLE ItemTable(key TEXT,value TEXT)')
db.execute('INSERT INTO ItemTable VALUES (?,?)',('secret://aicoding.auth.userInfo',sys.argv[2]))
db.commit()
`
	if out, err := exec.Command("python3", "-c", script, db, string(data)).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	before, _ := os.ReadFile(db)
	decoded, supported, err := readDesktopUser(root)
	if err != nil || !supported || !bytes.Equal(decoded, plain) {
		t.Fatalf("SQLite login: %v", err)
	}
	after, _ := os.ReadFile(db)
	if !bytes.Equal(before, after) {
		t.Fatal("credential database modified")
	}
	// Exercise v11 through a synthetic Secret Service command; an unavailable
	// keyring must return an error rather than trying the basic-store password.
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "secret-tool"), []byte("#!/bin/sh\nprintf 'peanuts\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	workbenchSealed := append([]byte(nil), sealed...)
	workbenchSealed[2] = '1'
	if err := os.WriteFile(filepath.Join(root, "auth.v1.dat"), workbenchSealed, 0600); err != nil {
		t.Fatal(err)
	}
	workbenchPlain, workbenchSupported, workbenchErr = readWorkbenchUser(root)
	if workbenchErr != nil || !workbenchSupported || !bytes.Equal(workbenchPlain, plain) {
		t.Fatalf("workbench Secret Service login: %v", workbenchErr)
	}
	numbers[2] = int('1')
	data, _ = json.Marshal(map[string]any{"data": numbers})
	update := `import sqlite3,sys
db=sqlite3.connect(sys.argv[1])
db.execute('UPDATE ItemTable SET value=?',(sys.argv[2],))
db.commit()
`
	if out, err := exec.Command("python3", "-c", update, db, string(data)).CombinedOutput(); err != nil {
		t.Fatalf("update: %v %s", err, out)
	}
	decoded, supported, err = readDesktopUser(root)
	if err != nil || !supported || !bytes.Equal(decoded, plain) {
		t.Fatalf("v11 keyring login: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tools, "secret-tool"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readDesktopUser(root); err == nil {
		t.Fatal("missing v11 keyring silently accepted")
	}
	if err := os.WriteFile(filepath.Join(tools, "secret-tool"), []byte("#!/bin/sh\nprintf 'peanuts\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "SharedClientCache", "cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"machine_token.json": `{"id":"machine","token":"token","version":"1.34.0"}`,
		"cache.json":         `{"qoderCN20RegionConfig":{"preferredCenterNode":{"endpoint":"https://catalog.invalid"}}}`,
		"status.json":        `{"logged_in":true}`,
	} {
		if err := os.WriteFile(filepath.Join(cache, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LINGMA_CACHE_DIR", root)
	for _, policy := range []CredentialPickPolicy{CredentialPickAuto, CredentialPickNewest, CredentialPickLongest} {
		cred, err := LoadCredentialByPolicy("", policy)
		if err != nil || cred.Desktop == nil || cred.UserID != "linux-user" {
			t.Fatalf("policy %s lost desktop login: %v", policy, err)
		}
	}
}
