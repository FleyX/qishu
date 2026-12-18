package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"regexp"
	"syscall"
	"time"
)

func certificate(dir string, ip net.IP) (tls.Certificate, error) {
	path := filepath.Join(dir, "https.pem")
	var empty tls.Certificate
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if err := createCertificate(dir, path, ip); err != nil {
			return empty, errors.New("生成 HTTPS 证书失败，请检查状态目录权限和空间")
		}
	}
	unsafe := errors.New("请检查状态目录 https.pem 的属主、0400 或 0600 权限、链接、密钥及有效期，保留原件后恢复可信备份")
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return empty, unsafe
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, unsafe
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || (info.Mode() != 0600 && info.Mode() != 0400) || info.Size() > 65536 {
		return empty, unsafe
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != os.Getuid() || stat.Nlink != 1 {
		return empty, unsafe
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return empty, unsafe
	}
	pair, err := config.ParseCertificate(data)
	if err != nil {
		return empty, unsafe
	}
	return pair, nil
}

func createCertificate(dir, path string, ip net.IP) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		NotBefore:   now.Add(-5 * time.Minute),
		NotAfter:    now.AddDate(1, 0, 0),
		DNSNames:    []string{"localhost"},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	// 仅首次签发时加入部署域名，升级不得更换用户已核对的证书。
	if name := os.Getenv("QISHU_TLS_DNS_NAME"); name != "" {
		valid, _ := regexp.MatchString(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{1,63}$`, name)
		if len(name) > 253 || !valid {
			return errors.New("证书域名无效")
		}
		tmpl.DNSNames = append(tmpl.DNSNames, name)
	}
	if ip.IsUnspecified() {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return err
		}
		for _, addr := range addrs {
			if n, ok := addr.(*net.IPNet); ok {
				tmpl.IPAddresses = append(tmpl.IPAddresses, n.IP)
			}
		}
	} else {
		tmpl.IPAddresses = []net.IP{ip}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	secret, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	// 同一私密文件保存证书和私钥，完整写入后再发布，避免覆盖已有目标。
	f, err := os.CreateTemp(dir, ".https-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err == nil {
		err = pem.Encode(f, &pem.Block{Type: "EC PRIVATE KEY", Bytes: secret})
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), path)
}
