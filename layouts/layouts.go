// Package layouts holds the stock layouts, as data, embedded in the program
// (docs/04-stock-and-layout.md, "What is printed, and where"). A new stock is
// a new file here, not new code. business/domain/layout/layoutbus reads them.
//
// The envelopes are in envelope/, apart, so that one is never offered as a
// check's stock (docs/04, "The envelope").
package layouts

import "embed"

// FS is every layout, by file name: <name>.toml for a stock, and
// envelope/<name>.toml for an envelope.
//
//go:embed *.toml envelope/*.toml
var FS embed.FS
