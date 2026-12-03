module github.com/stavhadas/thin-ha

go 1.27.0

toolchain go1.27.4

require (
	github.com/mochi-mqtt/server/v2 v2.7.9
	go.uber.org/goleak v1.3.0
)

require (
	github.com/gorilla/websocket v1.5.0 // indirect
	github.com/rs/xid v1.4.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

ignore (
	./tools/ci/node_modules
	./web/node_modules
)
