package secretbox

import "encoding/binary"

// AAD builds the additional authenticated data that binds a ciphertext to what
// it belongs to: purpose names the kind of value (so a ciphertext sealed for one
// use never opens as another) and parts identify the owner, normally immutable
// ids. Every element is length-prefixed, so no part can contain a separator that
// makes two different lists encode to the same bytes.
//
// The encoding is part of the stored ciphertext's format: changing it, or the
// arguments a caller passes, makes existing values undecryptable.
func AAD(purpose string, parts ...string) []byte {
	out := appendPart(nil, purpose)
	for _, p := range parts {
		out = appendPart(out, p)
	}
	return out
}

func appendPart(out []byte, part string) []byte {
	out = binary.AppendUvarint(out, uint64(len(part)))
	return append(out, part...)
}
