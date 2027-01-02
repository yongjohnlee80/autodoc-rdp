module github.com/yongjohnlee80/autodoc-rdp

go 1.26.12

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/yongjohnlee80/autodoc v0.3.23
	github.com/yongjohnlee80/autodoc-rdp/remote v0.0.0
	github.com/yongjohnlee80/golib v0.8.73
	golang.org/x/image v0.45.0
)

require (
	github.com/casvisor/gordp v1.9.0 // indirect
	github.com/hashicorp/go-uuid v1.0.3 // indirect
	github.com/indece-official/go-ebcdic v1.2.0 // indirect
	github.com/jcmturner/aescts/v2 v2.0.0 // indirect
	github.com/jcmturner/dnsutils/v2 v2.0.0 // indirect
	github.com/jcmturner/gofork v1.7.6 // indirect
	github.com/jcmturner/goidentity/v6 v6.0.1 // indirect
	github.com/jcmturner/gokrb5/v8 v8.4.4 // indirect
	github.com/jcmturner/rpc/v2 v2.0.3 // indirect
	github.com/oiweiwei/go-msrpc v1.1.5 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/yongjohnlee80/autodoc-rdp/remote => ./remote

replace github.com/casvisor/gordp => github.com/yongjohnlee80/gordp v1.9.1-0.20270102125757-d324adc61711
