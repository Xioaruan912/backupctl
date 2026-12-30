package webapi

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const passwordIterations = 210000

type passwordRecord struct {
	Version int    `json:"version"`
	Salt    string `json:"salt"`
	Digest  string `json:"digest"`
}

func SetPassword(root, password string) error {
	if password == "" || len(password) > 256 {
		return fmt.Errorf("口令不能为空或超过 256 字节")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	if err != nil {
		return err
	}
	record := passwordRecord{Version: 1, Salt: hex.EncodeToString(salt), Digest: hex.EncodeToString(key)}
	data, _ := json.Marshal(record)
	dir := filepath.Join(root, "state")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".web-password-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.Chmod(0600)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(f.Name(), filepath.Join(dir, "web-password.json"))
}
func readPassword(root string) (*passwordRecord, error) {
	data, err := os.ReadFile(filepath.Join(root, "state", "web-password.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record passwordRecord
	if err = json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("登录口令文件损坏，请重设口令")
	}
	salt, e := hex.DecodeString(record.Salt)
	digest, e2 := hex.DecodeString(record.Digest)
	if e != nil || e2 != nil || len(salt) != 16 || len(digest) != 32 || record.Version != 1 {
		return nil, fmt.Errorf("登录口令文件无效，请重设口令")
	}
	return &record, nil
}
func (p *passwordRecord) verify(password string) bool {
	if p == nil || len(password) > 256 {
		return false
	}
	salt, _ := hex.DecodeString(p.Salt)
	digest, _ := hex.DecodeString(p.Digest)
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	return err == nil && subtle.ConstantTimeCompare(key, digest) == 1
}
