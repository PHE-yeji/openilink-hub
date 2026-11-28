# SILK source provenance

This directory contains the library sources from github.com/youthlin/silk
v0.0.4 (the version pinned by the Hub). Its command-line tools and audio
test fixtures are omitted. The Go wrapper's MIT license is retained in LICENSE;
the SILK C/assembly files retain their original Skype license headers.

Original module checksum: h1:BhE/7QHvlOj0QQS7CIyGuNyWnTWqTaeq5v7jJ8/asWU=
Original go.mod checksum: h1:5rsiA9UPJoXecMP3KLz6MAZGBNAPzIE13id8isu49/U=

Local source change: internal/decode.go passes C.size_t to C.malloc instead
of C.ulong. On 64-bit Windows, unsigned long is 32 bits while size_t is
pointer-sized. The portable cast works on Windows, Linux and macOS and keeps
the encoder/decoder API and codec source unchanged.

The root go.mod replacement is relative to this checked-in directory. No
external modfile, patched module cache, external executable or codec DLL is
needed. Regression coverage lives in internal/provider/ilink in the Hub.
