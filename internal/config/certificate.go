package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"time"
)

// ParseCertificate 只检查给定内容，备份时不能触发证书生成。
func ParseCertificate(data []byte) (tls.Certificate, error) {
	var empty tls.Certificate
	unsafe := errors.New("HTTPS 证书无效")
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return empty, unsafe
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
		return empty, unsafe
	}
	return pair, nil
}
