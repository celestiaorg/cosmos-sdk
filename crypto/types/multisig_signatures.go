package types

import (
	"fmt"
	"io"
)

// UnmarshalMultiSignatureSignatures decodes bz as a MultiSignature, like
// (*MultiSignature).Unmarshal, but returns the signatures as sub-slices of bz
// instead of copies. It accepts and rejects exactly the same inputs, with the
// same errors. hasUnrecognized reports whether bz holds fields that
// MultiSignature does not define (what Unmarshal stores in XXX_unrecognized).
//
// Callers that decode nested multisignatures must use this function: with
// Unmarshal, every nesting level holds its own copy of the remaining bytes,
// so memory grows with the nesting depth times the signature size.
//
// The returned signatures alias bz. Callers must not modify them.
func UnmarshalMultiSignatureSignatures(dAtA []byte) (signatures [][]byte, hasUnrecognized bool, err error) {
	// This is the body of the generated (*MultiSignature).Unmarshal with two
	// changes: field 1 is a sub-slice, and unknown fields are only recorded.
	l := len(dAtA)
	iNdEx := 0
	for iNdEx < l {
		preIndex := iNdEx
		var wire uint64
		for shift := uint(0); ; shift += 7 {
			if shift >= 64 {
				return nil, false, ErrIntOverflowMultisig
			}
			if iNdEx >= l {
				return nil, false, io.ErrUnexpectedEOF
			}
			b := dAtA[iNdEx]
			iNdEx++
			wire |= uint64(b&0x7F) << shift
			if b < 0x80 {
				break
			}
		}
		fieldNum := int32(wire >> 3)
		wireType := int(wire & 0x7)
		if wireType == 4 {
			return nil, false, fmt.Errorf("proto: MultiSignature: wiretype end group for non-group")
		}
		if fieldNum <= 0 {
			return nil, false, fmt.Errorf("proto: MultiSignature: illegal tag %d (wire type %d)", fieldNum, wire)
		}
		switch fieldNum {
		case 1:
			if wireType != 2 {
				return nil, false, fmt.Errorf("proto: wrong wireType = %d for field Signatures", wireType)
			}
			var byteLen int
			for shift := uint(0); ; shift += 7 {
				if shift >= 64 {
					return nil, false, ErrIntOverflowMultisig
				}
				if iNdEx >= l {
					return nil, false, io.ErrUnexpectedEOF
				}
				b := dAtA[iNdEx]
				iNdEx++
				byteLen |= int(b&0x7F) << shift
				if b < 0x80 {
					break
				}
			}
			if byteLen < 0 {
				return nil, false, ErrInvalidLengthMultisig
			}
			postIndex := iNdEx + byteLen
			if postIndex < 0 {
				return nil, false, ErrInvalidLengthMultisig
			}
			if postIndex > l {
				return nil, false, io.ErrUnexpectedEOF
			}
			// The capacity limit stops an append to one signature from
			// overwriting the next.
			signatures = append(signatures, dAtA[iNdEx:postIndex:postIndex])
			iNdEx = postIndex
		default:
			iNdEx = preIndex
			skippy, err := skipMultisig(dAtA[iNdEx:])
			if err != nil {
				return nil, false, err
			}
			if (skippy < 0) || (iNdEx+skippy) < 0 {
				return nil, false, ErrInvalidLengthMultisig
			}
			if (iNdEx + skippy) > l {
				return nil, false, io.ErrUnexpectedEOF
			}
			if skippy > 0 {
				hasUnrecognized = true
			}
			iNdEx += skippy
		}
	}

	if iNdEx > l {
		return nil, false, io.ErrUnexpectedEOF
	}
	return signatures, hasUnrecognized, nil
}
