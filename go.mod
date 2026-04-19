module github.com/brandontroidl/aegis

go 1.22

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/brandontroidl/noesis v1.0.0
	github.com/mattn/go-sqlite3 v1.14.42
)

// Use the local Noesis checkout for development. Publish Noesis and drop
// this directive when you're ready to consume it as a versioned dependency.
replace github.com/brandontroidl/noesis => ../Noesis
