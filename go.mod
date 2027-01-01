module github.com/yongjohnlee80/autodoc-rdp

go 1.26.0

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/yongjohnlee80/autodoc-rdp/remote v0.0.0
)

require golang.org/x/image v0.45.0 // indirect

replace github.com/yongjohnlee80/autodoc-rdp/remote => ./remote
