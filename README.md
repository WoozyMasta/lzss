# lzss

[lzss][lzss] is a Go implementation of the LZSS:8bit variant
used by some archive and texture formats.
It is not interchangeable with classic Okumura or Apple LZSS implementations.

## When to use it

Use this package when you need to read or write
data compatible with this specific variant.
Decoding requires the expected uncompressed size,
and block options let you match the checksum behavior of the source format.

## Installation

```sh
go get github.com/woozymasta/lzss@latest
```

## Use

```go
func roundTrip(src []byte) ([]byte, error) {
    compressed, err := lzss.Compress(src, nil)
    if err != nil {
        return nil, err
    }

    return lzss.Decompress(compressed, len(src), nil)
}
```

For bounded-memory stream processing,
use `CompressToWriter` and `DecompressToWriter`.  
Reader-based decoders require `io.ByteReader`;
wrap other sources in `bufio.Reader` and reuse it across adjacent blocks.
For repeated blocks,
`AppendCompress` and `DecompressInto` let callers reuse output buffers.

Pass `nil` to use defaults.
A zero-value `Options{}` disables checksum verification,
while `CompressOptions{}` disables match searches.
To change one setting while keeping the other defaults,
start with `DefaultOptions()` or `DefaultCompressOptions()`.

`DecompressToWriter` may write output before it verifies the checksum.
Use the output only when it returns no error;
stage it in a caller-owned buffer or file when atomic output is required.

<!-- links -->

[lzss]: https://pkg.go.dev/github.com/woozymasta/lzss
