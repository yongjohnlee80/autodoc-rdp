//go:build linux

// autodoc-rdp is the remote desktop, a plugin of AutoDoc's: AutoDoc starts it as its plugin.toml says.
package main

import (
	"context"
	"log"
	"syscall"

	"github.com/yongjohnlee80/autodoc/plugin"

	"github.com/yongjohnlee80/autodoc-rdp/internal/card"
	"github.com/yongjohnlee80/autodoc-rdp/internal/store"
	"github.com/yongjohnlee80/autodoc-rdp/remote/rdp"
)

// mostMemory bounds what the plugin may take, its pictures included. A server that is out to harm it could have it
// make room for more than the machine has: it then ends, and AutoDoc says so and goes on.
const mostMemory = 1 << 30

// rlimitData is RLIMIT_DATA, which package syscall has for some machines only.
const rlimitData = 2

func main() {
	log.SetFlags(log.Ltime)
	most := syscall.Rlimit{}
	err := syscall.Getrlimit(rlimitData, &most)
	if err == nil {
		most.Cur, most.Max = min(most.Cur, mostMemory), min(most.Max, mostMemory) // a lower one stays
		err = syscall.Setrlimit(rlimitData, &most)
	}
	if err != nil {
		log.Fatalf("bounding the memory: %v", err)
	}
	st, err := store.Default()
	if err != nil {
		log.Fatal(err)
	}
	if err := plugin.Serve(context.Background(), card.New(rdp.Engine{}, st)); err != nil {
		log.Fatal(err)
	}
}
