module github.com/junjiewwang/kiri-link/docker

go 1.25.0

require (
	github.com/junjiewwang/kiri-link/docker/capture v0.0.0
	gvisor.dev/gvisor v0.0.0-20240916094835-a174eb65023f
)

replace github.com/junjiewwang/kiri-link/docker/capture => ./capture

require (
	github.com/google/btree v1.1.2 // indirect
	golang.org/x/sys v0.41.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)
