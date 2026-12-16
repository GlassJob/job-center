package version

// Version 由构建时 -ldflags 注入；本地 go run 默认为 dev。
var Version = "dev"
