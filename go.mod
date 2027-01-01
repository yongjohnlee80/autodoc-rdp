module github.com/yongjohnlee80/autodoc-rdp

go 1.26.12

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/yongjohnlee80/autodoc-rdp/remote v0.0.0
)

require (
	github.com/yongjohnlee80/autodoc v0.3.21 // indirect
	golang.org/x/image v0.45.0 // indirect
)

replace github.com/yongjohnlee80/autodoc-rdp/remote => ./remote
