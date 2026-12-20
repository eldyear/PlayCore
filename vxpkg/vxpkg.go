// Package vxpkg — подписанный пакет обновления Vexel (файл .vxu).
//
// Устройство файла: строка JSON с описанием, строка подписи (base64), дальше содержимое.
// Подпись (RSA-3072, PKCS#1 v1.5, SHA-256) покрывает строку описания, а в ней — SHA-256 содержимого,
// поэтому подменить нельзя ни версию, ни назначение, ни файлы. Тот же разбор в лаунчере:
// client/Club.Core/UpdatePackage.cs.
package vxpkg

import (
	"bufio"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	format       = "vexel1"
	KindLauncher = "launcher"
)

// KindServer — сборка сервера под конкретную систему.
func KindServer(goos, goarch string) string { return "server-" + goos + "-" + goarch }

// PublicPEM — открытый ключ обновлений. Закрытый — в ~/.vexel/update-key.pem, в git его нет.
//
//go:embed update-pub.pem
var PublicPEM []byte

type Header struct {
	Format  string `json:"format"`
	Kind    string `json:"kind"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// Open проверяет подпись и содержимое целиком. Возвращает описание и смещение содержимого.
func Open(path string) (Header, int64, error) {
	var h Header
	f, err := os.Open(path)
	if err != nil {
		return h, 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	head, err1 := r.ReadSlice('\n')
	head = append([]byte(nil), head...)
	sig, err2 := r.ReadSlice('\n')
	if err1 != nil || err2 != nil {
		return h, 0, errors.New("это не пакет обновления Vexel (.vxu)")
	}
	off := int64(len(head) + len(sig))
	body := head[:len(head)-1]
	if json.Unmarshal(body, &h) != nil || h.Format != format {
		return h, 0, errors.New("это не пакет обновления Vexel (.vxu)")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil {
		return h, 0, errors.New("подпись пакета повреждена")
	}
	pub, err := publicKey()
	if err != nil {
		return h, 0, err
	}
	sum := sha256.Sum256(body)
	if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], raw) != nil {
		return h, 0, errors.New("подпись не подходит: пакет собран не владельцем Vexel или изменён")
	}
	if _, ok := parse(h.Version); !ok {
		return h, 0, errors.New("непонятная версия в пакете: " + h.Version)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, r)
	if err != nil {
		return h, 0, err
	}
	if n != h.Size || hex.EncodeToString(hash.Sum(nil)) != h.SHA256 {
		return h, 0, errors.New("файл повреждён или загружен не полностью")
	}
	return h, off, nil
}

func publicKey() (*rsa.PublicKey, error) {
	b, _ := pem.Decode(PublicPEM)
	if b == nil {
		return nil, errors.New("нет открытого ключа обновлений")
	}
	k, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("ключ обновлений не RSA")
	}
	return pub, nil
}

// Write собирает и подписывает пакет.
func Write(path, kind, version string, payload []byte, key *rsa.PrivateKey) error {
	if _, ok := parse(version); !ok {
		return fmt.Errorf("версия должна быть вида 1.2.3, а не %q", version)
	}
	sum := sha256.Sum256(payload)
	head, err := json.Marshal(Header{format, kind, version, hex.EncodeToString(sum[:]), int64(len(payload))})
	if err != nil {
		return err
	}
	hs := sha256.Sum256(head)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hs[:])
	if err != nil {
		return err
	}
	out := append(append([]byte{}, head...), '\n')
	out = append(out, base64.StdEncoding.EncodeToString(sig)+"\n"...)
	return os.WriteFile(path, append(out, payload...), 0644)
}

// Newer — версия a новее b. Непонятная версия старше любой.
func Newer(a, b string) bool {
	x, okA := parse(a)
	y, okB := parse(b)
	if !okA || !okB {
		return okA && !okB
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func parse(v string) (out [3]int, ok bool) {
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return out, false
	}
	for i, s := range p {
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil {
			return out, false
		}
		out[i] = int(n)
	}
	return out, true
}
