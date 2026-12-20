// vxpack — ключ обновлений и упаковка пакетов .vxu. Обычно вызывается из scripts/release.sh.
//
//	go run ./tools/vxpack keygen                          — создать ключ (один раз на проект)
//	go run ./tools/vxpack pack ВИД ВЕРСИЯ ФАЙЛ|ПАПКА ВЫХОД — собрать и подписать пакет
package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"easy_lock/vxpkg"
)

const (
	pubGo = "vxpkg/update-pub.pem"
	pubCS = "client/Club.Core/update-pub.pem" // копия: сборка лаунчера видит только client/
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}
}

func run(a []string) error {
	if len(a) == 1 && a[0] == "keygen" {
		return keygen()
	}
	if len(a) == 5 && a[0] == "pack" {
		return pack(a[1], a[2], a[3], a[4])
	}
	return errors.New("vxpack keygen | vxpack pack ВИД ВЕРСИЯ ФАЙЛ|ПАПКА ВЫХОД")
}

func keyPath() string {
	if p := os.Getenv("VEXEL_UPDATE_KEY"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".vexel", "update-key.pem")
}

func keygen() error {
	path := keyPath()
	if _, err := os.Stat(path); err == nil {
		return errors.New("ключ уже есть: " + path + ". Новый ключ отрезал бы установленные лаунчеры от обновлений")
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), 0600); err != nil {
		return err
	}
	for _, p := range []string{pubGo, pubCS} {
		if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}), 0644); err != nil {
			return err
		}
	}
	fmt.Println("Ключ обновлений:", path, "— сохраните копию (scripts/secrets.sh pack), в git его не класть")
	return nil
}

func pack(kind, version, src, out string) error {
	raw, err := os.ReadFile(keyPath())
	if err != nil {
		return errors.New("нет ключа обновлений " + keyPath() + ": перенесите его через scripts/secrets.sh unpack")
	}
	b, _ := pem.Decode(raw)
	if b == nil {
		return errors.New("файл ключа повреждён")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return err
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return errors.New("ключ обновлений не RSA")
	}
	var payload []byte
	if kind == vxpkg.KindLauncher {
		payload, err = zipDir(src)
	} else {
		payload, err = os.ReadFile(src)
	}
	if err != nil {
		return err
	}
	if err := vxpkg.Write(out, kind, version, payload, key); err != nil {
		return err
	}
	h, _, err := vxpkg.Open(out) // заодно проверяем, что ключ подходит к открытому из репозитория
	if err != nil {
		os.Remove(out)
		return err
	}
	fmt.Printf("%s  (%s %s, %.1f МБ)\n", out, h.Kind, h.Version, float64(h.Size)/(1<<20))
	return nil
}

// zipDir — папка лаунчера без настроек конкретного ПК.
func zipDir(dir string) ([]byte, error) {
	for _, need := range []string{"ClubShell.exe", "ClubShell.dll", "ClubAgent.Service.exe", "ClubAgent.Service.dll"} {
		if _, err := os.Stat(filepath.Join(dir, need)); err != nil {
			return nil, errors.New("в сборке нет " + need + ": соберите лаунчер через client/build.sh")
		}
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "games" || strings.HasPrefix(rel, ".update") {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == "agent.json" || strings.HasSuffix(rel, ".pdb") || strings.HasSuffix(rel, ".log") {
			return nil
		}
		w, err := z.Create(rel)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
