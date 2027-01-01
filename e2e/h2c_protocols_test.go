package e2e

import "net/http"

// h2cProtocols makes a test server speak HTTP/1.1 and unencrypted HTTP/2 (prior knowledge), which is what
// gRPC clients dialling with insecure credentials need.
func h2cProtocols() *http.Protocols {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return protocols
}
