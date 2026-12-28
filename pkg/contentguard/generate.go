package contentguard

// The generated DFA tables are checked in, so a normal build never needs
// Ragel. Regenerate them only when a .rl source changes, and commit the .rl
// source and its generated *_ragel.go file together.
//
// ragel-go is required and is not the same binary as ragel: Ragel 7.x ships one
// host-language binary per language, and the generic ragel binary emits C for
// these machines.
//
//go:generate ragel-go -G2 -o hidden_ragel.go hidden.rl
//go:generate gofmt -w hidden_ragel.go
//go:generate ragel-go -G2 -o markers_ragel.go markers.rl
//go:generate gofmt -w markers_ragel.go
//go:generate ragel-go -G2 -o links_ragel.go links.rl
//go:generate gofmt -w links_ragel.go
//go:generate ragel-go -G2 -o candidates_ragel.go candidates.rl
//go:generate gofmt -w candidates_ragel.go
//go:generate ragel-go -G2 -o base64_ragel.go base64.rl
//go:generate gofmt -w base64_ragel.go
