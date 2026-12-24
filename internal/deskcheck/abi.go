package deskcheck

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"
)

// Address and Hash hold raw bytes so comparisons do not depend on hex casing.
type Address [20]byte
type Hash [32]byte

func decodeWords(input string, count int) ([]byte, error) {
	if len(input) != 2+count*64 || !strings.HasPrefix(input, "0x") {
		return nil, errors.New("invalid ABI hex prefix or word count")
	}
	data, err := hex.DecodeString(input[2:])
	if err != nil {
		return nil, errors.New("invalid ABI hex digits")
	}
	return data, nil
}

func decodeWordUint(word []byte, bits int) (uint64, error) {
	n := new(big.Int).SetBytes(word)
	if n.BitLen() > bits {
		return 0, errors.New("ABI value exceeds declared width")
	}
	return n.Uint64(), nil
}

// DecodeABIUint64 decodes one static unsigned ABI word without truncation.
func DecodeABIUint64(input string) (uint64, error) {
	word, err := decodeWords(input, 1)
	if err != nil {
		return 0, err
	}
	return decodeWordUint(word, 64)
}

// DecodeABIBool accepts only canonical single-word ABI booleans.
func DecodeABIBool(input string) (bool, error) {
	word, err := decodeWords(input, 1)
	if err != nil {
		return false, err
	}
	n, err := decodeWordUint(word, 1)
	return n == 1, err
}

// DecodeQuantityUint64 decodes a JSON-RPC quantity without accepting padding or overflow.
func DecodeQuantityUint64(input string) (uint64, error) {
	if len(input) < 3 || len(input) > 18 || !strings.HasPrefix(input, "0x") ||
		(len(input) > 3 && input[2] == '0') {
		return 0, errors.New("invalid hex quantity")
	}
	for _, digit := range input[2:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", digit) {
			return 0, errors.New("invalid hex quantity")
		}
	}
	return strconv.ParseUint(input[2:], 16, 64)
}

func decodeAddress(word []byte) (Address, error) {
	if _, err := decodeWordUint(word[:12], 0); err != nil {
		return Address{}, errors.New("ABI address padding is nonzero")
	}
	return Address(word[12:]), nil
}

// DecodeBid decodes the complete static return of bid(uint256). MaxFeeBPS is
// separately supplied by Reader.Bid from bidMaxFeeBps at the same anchor.
func DecodeBid(input string) (Bid, error) {
	data, err := decodeWords(input, 7)
	if err != nil {
		return Bid{}, err
	}
	bidder, err := decodeAddress(data[:32])
	if err != nil {
		return Bid{}, err
	}
	lock, err := decodeWordUint(data[32:64], 8)
	if err != nil {
		return Bid{}, err
	}
	discount, err := decodeWordUint(data[64:96], 16)
	if err != nil {
		return Bid{}, err
	}
	height, err := decodeWordUint(data[96:128], 64)
	if err != nil {
		return Bid{}, err
	}
	active, err := decodeWordUint(data[128:160], 1)
	if err != nil {
		return Bid{}, err
	}
	recipient, err := decodeAddress(data[192:])
	if err != nil {
		return Bid{}, err
	}
	return Bid{
		Bidder: bidder, LockByte: uint8(lock), DiscountBPS: uint16(discount),
		MaxUnlockHeight: height, Active: active == 1,
		Escrow: new(big.Int).SetBytes(data[160:192]), Recipient: recipient,
	}, nil
}
