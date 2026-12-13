// 仅用于隔离容器。透传字节，保留 Web 回环监听和端到端 TLS 握手。
package main

import (
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "cert" {
		// 只输出解析后的证书，避免将同文件的私钥带出容器。
		const path = "/var/lib/qishu/https.pem"
		pair, err := tls.LoadX509KeyPair(path, path)
		if err != nil {
			log.Fatal(err)
		}
		if err := pem.Encode(os.Stdout, &pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 {
		probe()
		return
	}
	listener, err := net.Listen("tcp4", ":17380")
	if err != nil {
		log.Fatal(err)
	}
	for {
		client, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go forward(client)
	}
}

func forward(client net.Conn) {
	defer client.Close()
	server, err := net.DialTimeout("tcp4", "127.0.0.1:7380", 2*time.Second)
	if err != nil {
		return
	}
	defer server.Close()
	go func() {
		io.Copy(server, client)
		server.(*net.TCPConn).CloseWrite()
	}()
	io.Copy(client, server)
}

// 同组的无关账户必须能连接，但不能得到诊断结果。
func probe() {
	c, err := net.DialTimeout("unix", "/run/qishu/helper.sock", time.Second)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		log.Fatal(err)
	}
	_, err = io.WriteString(c, "diagnose helper.sock\n")
	if err == nil {
		err = c.(*net.UnixConn).CloseWrite()
	}
	if err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, syscall.ENOTCONN) && !errors.Is(err, syscall.ECONNRESET) {
		log.Fatal(err)
	}
	data, err := io.ReadAll(io.LimitReader(c, 64))
	if os.Getuid() == 17000 {
		if err != nil || string(data) != "helper.sock ok\n" {
			log.Fatal("diagnostic failed")
		}
	} else if len(data) != 0 || (err != nil && !errors.Is(err, syscall.ECONNRESET)) {
		log.Fatal("unexpected diagnostic response")
	}
}
