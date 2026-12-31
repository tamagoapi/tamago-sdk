module github.com/tamagoapi/tamago-sdk/examples/go

go 1.26.0

require (
	github.com/klauspost/compress v1.21.0
	github.com/tamagoapi/tamago-sdk/go v0.0.0
)

require golang.org/x/net v0.65.0 // indirect

replace github.com/tamagoapi/tamago-sdk/go => ../../go
