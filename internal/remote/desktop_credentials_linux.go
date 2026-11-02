package remote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Read SQLite in read-only mode using Ubuntu's Python standard library. Neither
// the database nor the desktop keyring is copied or modified.
func readDesktopUser(root string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	script := `import sqlite3,sys,pathlib
db=sqlite3.connect(pathlib.Path(sys.argv[1]).resolve().as_uri()+'?mode=ro',uri=True)
row=db.execute("SELECT value FROM ItemTable WHERE key='secret://aicoding.auth.userInfo'").fetchone()
if row is None: sys.exit(2)
sys.stdout.write(row[0])
`
	data, err := exec.CommandContext(ctx, "python3", "-c", script, filepath.Join(root, "User", "globalStorage", "state.vscdb")).Output()
	if err != nil {
		return nil, true, fmt.Errorf("读取 QoderCN 登录数据库失败，请确认已登录且已安装 python3")
	}
	var envelope struct {
		Data []byte `json:"data"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return nil, true, fmt.Errorf("invalid Electron credential envelope")
	}
	sealed := envelope.Data
	return decryptLinuxUser(root, sealed, ctx)
}

func readWorkbenchUser(root string) ([]byte, bool, error) {
	sealed, err := os.ReadFile(filepath.Join(root, "auth.v1.dat"))
	if err != nil {
		return nil, true, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return decryptLinuxUser(root, sealed, ctx)
}

func decryptLinuxUser(root string, sealed []byte, ctx context.Context) ([]byte, bool, error) {
	if len(sealed) < 3 {
		return nil, true, fmt.Errorf("invalid Linux Electron credential")
	}
	// Chromium's v10 basic store uses a fixed password; v11 requires the
	// actual desktop Secret Service password and must never fall back to v10.
	if string(sealed[:3]) == "v10" {
		plain, err := decryptLinuxDesktopSecret(sealed, []byte("peanuts"))
		return plain, true, err
	}
	if string(sealed[:3]) != "v11" {
		return nil, true, fmt.Errorf("unsupported Linux Electron credential encryption")
	}
	for _, application := range []string{"qoder-cn", "com.qodercn.app.stable", "Qoder CN App", "qodercn", "QoderCN"} {
		password, err := exec.CommandContext(ctx, "secret-tool", "lookup", "application", application).Output()
		if err != nil {
			continue
		}
		password = bytes.TrimSuffix(password, []byte("\n"))
		if len(password) == 0 {
			continue
		}
		plain, decryptErr := decryptLinuxDesktopSecret(sealed, password)
		clear(password)
		if decryptErr == nil {
			return plain, true, nil
		}
	}
	return nil, true, fmt.Errorf("无法解锁 QoderCN 登录：请在同一桌面用户会话中运行、解锁钥匙环并安装 libsecret-tools；也可使用 Windows 导出的新版 credentials.json")
}

func decryptLinuxDesktopSecret(sealed, password []byte) ([]byte, error) {
	if len(sealed) < 3+aes.BlockSize || (string(sealed[:3]) != "v10" && string(sealed[:3]) != "v11") || (len(sealed)-3)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid Linux Electron encrypted payload")
	}
	// PBKDF2-HMAC-SHA1, one iteration, 16-byte key (Chromium Linux OSCrypt).
	mac := hmac.New(sha1.New, password)
	mac.Write([]byte("saltysalt"))
	mac.Write([]byte{0, 0, 0, 1})
	key := mac.Sum(nil)
	defer clear(key)
	block, err := aes.NewCipher(key[:16])
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(sealed)-3)
	cipher.NewCBCDecrypter(block, bytes.Repeat([]byte(" "), aes.BlockSize)).CryptBlocks(plain, sealed[3:])
	plain, err = unpadPKCS7(plain)
	if err != nil || !json.Valid(plain) {
		return nil, fmt.Errorf("unable to decrypt Linux Electron login")
	}
	return plain, nil
}
