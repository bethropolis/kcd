package sdp

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// kdeConnectUUIDString is the RFCOMM service UUID KDE Connect advertises. The
// external test (package sdp_test) checks it against bluetooth.ServiceUUID.
const kdeConnectUUIDString = "185f3df4-3268-4e3f-9fca-d4d5059915bd"

func testServiceUUID(t *testing.T) [16]byte {
	t.Helper()
	var uuid [16]byte
	hex := strings.ReplaceAll(kdeConnectUUIDString, "-", "")
	if len(hex) != 32 {
		t.Fatalf("bad UUID literal %q", kdeConnectUUIDString)
	}
	for i := range uuid {
		var b byte
		for _, c := range hex[i*2 : i*2+2] {
			b <<= 4
			switch {
			case c >= '0' && c <= '9':
				b |= byte(c - '0')
			case c >= 'a' && c <= 'f':
				b |= byte(c-'a') + 10
			default:
				t.Fatalf("bad UUID literal %q", kdeConnectUUIDString)
			}
		}
		uuid[i] = b
	}
	return uuid
}

// Data element builders for hand-built fixtures.

func hdr(typ, sizeDesc uint8) byte { return typ<<3 | sizeDesc }

func element(typ, sizeDesc uint8, value []byte) []byte {
	return append([]byte{hdr(typ, sizeDesc)}, value...)
}

func uintElement(value ...byte) []byte {
	var sizeDesc uint8
	switch len(value) {
	case 1:
		sizeDesc = 0
	case 2:
		sizeDesc = 1
	case 4:
		sizeDesc = 2
	default:
		panic("uintElement: unsupported width")
	}
	return element(elementUint, sizeDesc, value)
}

func uuidElement(value ...byte) []byte {
	var sizeDesc uint8
	switch len(value) {
	case 2:
		sizeDesc = 1
	case 4:
		sizeDesc = 2
	case 16:
		sizeDesc = 4
	default:
		panic("uuidElement: unsupported width")
	}
	return element(elementUUID, sizeDesc, value)
}

// sequence wraps children with a one-byte length descriptor.
func sequence(children ...[]byte) []byte {
	body := bytes.Join(children, nil)
	return element(elementSequence, 5, append([]byte{byte(len(body))}, body...))
}

func attr(id uint16, value []byte) []byte {
	return append(uintElement(byte(id>>8), byte(id)), value...)
}

func protocolDescriptorList(channel uint8) []byte {
	return sequence(
		sequence(uuidElement(0x01, 0x00), uintElement(0x00, 0x03)), // L2CAP, PSM 3
		sequence(uuidElement(0x00, 0x03), uintElement(channel)),    // RFCOMM
	)
}

// kdeConnectAttributeList is a realistic attribute list: an unrelated
// attribute followed by the ProtocolDescriptorList.
func kdeConnectAttributeList(channel uint8) []byte {
	return bytes.Join([][]byte{
		attr(0x0000, uintElement(0x01, 0x00)),
		attr(AttributeIDProtocolDescriptorList, protocolDescriptorList(channel)),
	}, nil)
}

func responsePDU(txID uint16, current uint16, attrs, continuation []byte) []byte {
	params := []byte{byte(current >> 8), byte(current)}
	params = append(params, attrs...)
	params = append(params, byte(len(continuation)))
	params = append(params, continuation...)
	pdu := []byte{PDUIDServiceSearchAttributeResponse, byte(txID >> 8), byte(txID), byte(len(params) >> 8), byte(len(params))}
	return append(pdu, params...)
}

func validResponse(txID uint16, channel uint8) []byte {
	attrs := kdeConnectAttributeList(channel)
	return responsePDU(txID, uint16(len(attrs)), attrs, nil)
}

func TestEncodeServiceSearchAttributeRequest(t *testing.T) {
	uuid := testServiceUUID(t)
	got, err := EncodeServiceSearchAttributeRequest(0x1234, uuid, 0xFFFF)
	if err != nil {
		t.Fatalf("EncodeServiceSearchAttributeRequest: %v", err)
	}
	want := []byte{
		PDUIDServiceSearchAttributeRequest, 0x12, 0x34, 0x00, 0x1B,
		0x35, 0x11, 0x1C,
	}
	want = append(want, uuid[:]...)
	want = append(want,
		0xFF, 0xFF, // MaximumAttributeByteCount
		0x35, 0x03, 0x09, 0x00, 0x04, // AttributeIDList: ProtocolDescriptorList
		0x00, // ContinuationState
	)
	if !bytes.Equal(got, want) {
		t.Errorf("request mismatch\n got: %x\nwant: %x", got, want)
	}
}

func TestServiceSearchAttributeRequestContinuation(t *testing.T) {
	uuid := testServiceUUID(t)
	got, err := ServiceSearchAttribute(7, uuid, 0x0100, []byte{0x01, 0xAB})
	if err != nil {
		t.Fatalf("ServiceSearchAttribute: %v", err)
	}
	if !bytes.HasSuffix(got, []byte{0x02, 0x01, 0xAB}) {
		t.Errorf("request does not end with the continuation state: %x", got)
	}
	if got[0] != PDUIDServiceSearchAttributeRequest {
		t.Errorf("pdu id = 0x%02x", got[0])
	}

	if _, err := ServiceSearchAttribute(7, uuid, 0x0100, make([]byte, MaxContinuationBytes+1)); !errors.Is(err, ErrMalformed) {
		t.Errorf("oversized continuation state error = %v, want ErrMalformed", err)
	}
}

func TestDecodeServiceSearchAttributeResponse(t *testing.T) {
	attrs := kdeConnectAttributeList(4)
	half := len(attrs) / 2
	continuation := []byte{0x00, 0x02, 0xAB}
	trailing := validResponse(1, 4)
	trailing = append(trailing, 0xFF)
	badContinuationLength := validResponse(1, 4)
	badContinuationLength[len(badContinuationLength)-1] = 5

	tests := []struct {
		name     string
		pdu      []byte
		wantTx   uint16
		wantAttr []byte
		wantCont []byte
		wantErr  error
	}{
		{name: "valid", pdu: validResponse(0x1234, 4), wantTx: 0x1234, wantAttr: attrs},
		{
			name:     "continuation",
			pdu:      responsePDU(1, uint16(half), attrs[:half], continuation),
			wantTx:   1,
			wantAttr: attrs[:half],
			wantCont: continuation,
		},
		{name: "empty pdu", pdu: nil, wantErr: ErrMalformed},
		{name: "truncated header", pdu: []byte{PDUIDServiceSearchAttributeResponse, 0x00, 0x01}, wantErr: ErrMalformed},
		{name: "wrong pdu id", pdu: append([]byte{PDUIDServiceSearchAttributeRequest}, validResponse(1, 4)[1:]...), wantErr: ErrPDU},
		{name: "parameter length mismatch", pdu: validResponse(1, 4)[:len(validResponse(1, 4))-1], wantErr: ErrMalformed},
		{name: "trailing bytes", pdu: trailing, wantErr: ErrMalformed},
		{name: "short parameters", pdu: []byte{PDUIDServiceSearchAttributeResponse, 0, 1, 0, 2, 0, 0}, wantErr: ErrMalformed},
		{name: "truncated attribute list", pdu: responsePDU(1, uint16(len(attrs)+1), attrs, nil), wantErr: ErrMalformed},
		{name: "oversized list", pdu: responsePDU(1, 0xFFFF, nil, nil), wantErr: ErrMalformed},
		{name: "continuation length mismatch", pdu: badContinuationLength, wantErr: ErrMalformed},
		{name: "continuation over cap", pdu: responsePDU(1, 0, nil, make([]byte, MaxContinuationBytes+1)), wantErr: ErrMalformed},
		{name: "oversized pdu", pdu: make([]byte, MaxResponseBytes+1), wantErr: ErrMalformed},
		{
			name:    "peer error response",
			pdu:     []byte{PDUIDErrorResponse, 0x00, 0x01, 0x00, 0x02, 0x00, 0x04},
			wantErr: ErrPeerError,
		},
		{name: "truncated error response", pdu: []byte{PDUIDErrorResponse, 0x00, 0x01, 0x00, 0x01, 0x00}, wantErr: ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeServiceSearchAttributeResponse(tt.pdu)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.TransactionID != tt.wantTx {
				t.Errorf("transaction id = %d, want %d", got.TransactionID, tt.wantTx)
			}
			if !bytes.Equal(got.Attributes, tt.wantAttr) {
				t.Errorf("attributes = %x, want %x", got.Attributes, tt.wantAttr)
			}
			if !bytes.Equal(got.ContinuationState, tt.wantCont) {
				t.Errorf("continuation = %x, want %x", got.ContinuationState, tt.wantCont)
			}
		})
	}
}

// nested builds depth nested sequences around a uint8.
func nested(depth int) []byte {
	inner := uintElement(4)
	for range depth {
		inner = sequence(inner)
	}
	return inner
}

func TestRFCOMMChannel(t *testing.T) {
	rfcomm128 := uuidElement(0x00, 0x00, 0x00, 0x03, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0x80, 0x5F, 0x9B, 0x34, 0xFB)
	rfcomm32 := uuidElement(0x00, 0x00, 0x00, 0x03)

	manyElements := make([]byte, 0, (MaxElements+1)*3)
	for range MaxElements + 1 {
		manyElements = append(manyElements, attr(0x0000, uintElement(0))...)
	}

	tests := []struct {
		name      string
		attrs     []byte
		wantCh    uint8
		wantFound bool
		wantErr   bool
	}{
		{name: "valid", attrs: kdeConnectAttributeList(4), wantCh: 4, wantFound: true},
		{name: "empty", attrs: nil},
		{name: "no protocol descriptor list", attrs: attr(0x0000, uintElement(1))},
		{
			name:  "no rfcomm descriptor",
			attrs: attr(0x0004, sequence(sequence(uuidElement(0x01, 0x00), uintElement(0x00, 0x03)))),
		},
		{name: "rfcomm 128-bit uuid", attrs: attr(0x0004, sequence(sequence(rfcomm128, uintElement(4)))), wantCh: 4, wantFound: true},
		{name: "rfcomm 32-bit uuid", attrs: attr(0x0004, sequence(sequence(rfcomm32, uintElement(4)))), wantCh: 4, wantFound: true},
		{name: "channel zero", attrs: attr(0x0004, sequence(sequence(uuidElement(0x00, 0x03), uintElement(0)))), wantErr: true},
		{name: "channel 31", attrs: attr(0x0004, sequence(sequence(uuidElement(0x00, 0x03), uintElement(31)))), wantErr: true},
		{name: "rfcomm without channel", attrs: attr(0x0004, sequence(sequence(uuidElement(0x00, 0x03)))), wantErr: true},
		{name: "channel not uint8", attrs: attr(0x0004, sequence(sequence(uuidElement(0x00, 0x03), uintElement(0, 4)))), wantErr: true},
		{name: "protocol descriptor not sequence", attrs: attr(0x0004, sequence(uintElement(3))), wantErr: true},
		{name: "empty protocol descriptor", attrs: attr(0x0004, sequence(sequence())), wantErr: true},
		{name: "protocol id not uuid", attrs: attr(0x0004, sequence(sequence(uintElement(3), uintElement(4)))), wantErr: true},
		{name: "descriptor list not sequence", attrs: attr(0x0004, uintElement(1)), wantErr: true},
		{name: "truncated attribute id", attrs: []byte{0x00}, wantErr: true},
		{name: "truncated element", attrs: attr(0x0004, []byte{hdr(elementSequence, 5), 10, 0x09}), wantErr: true},
		{name: "oversized declared length", attrs: attr(0x0004, []byte{hdr(elementUint, 5), 0xFF, 0x01}), wantErr: true},
		{name: "absurd nesting", attrs: attr(0x0004, nested(40)), wantErr: true},
		{name: "unsupported element type", attrs: attr(0x0004, element(7, 0, []byte{0x01})), wantErr: true},
		{name: "too many elements", attrs: manyElements, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel, found, err := RFCOMMChannel(tt.attrs)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got channel %d found %v", channel, found)
				}
				if !errors.Is(err, ErrMalformed) {
					t.Errorf("error = %v, want ErrMalformed", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if found != tt.wantFound || channel != tt.wantCh {
				t.Errorf("RFCOMMChannel = (%d, %v), want (%d, %v)", channel, found, tt.wantCh, tt.wantFound)
			}
		})
	}
}

// fakeQuery serves canned responses and records the requests it sees.
type fakeQuery struct {
	responses [][]byte
	err       error
	requests  [][]byte
}

func (q *fakeQuery) query(request []byte) ([]byte, error) {
	q.requests = append(q.requests, append([]byte(nil), request...))
	if q.err != nil {
		return nil, q.err
	}
	if len(q.responses) == 0 {
		return nil, errors.New("fakeQuery: no responses left")
	}
	response := q.responses[0]
	q.responses = q.responses[1:]
	return response, nil
}

func TestServiceSearchAttributeExchange(t *testing.T) {
	uuid := testServiceUUID(t)
	attrs := kdeConnectAttributeList(4)
	half := len(attrs) / 2
	continuation := []byte{0x00, 0x01}

	t.Run("follows continuation", func(t *testing.T) {
		q := &fakeQuery{responses: [][]byte{
			responsePDU(9, uint16(half), attrs[:half], continuation),
			responsePDU(9, uint16(len(attrs)-half), attrs[half:], nil),
		}}
		got, err := ServiceSearchAttributeExchange(9, uuid, 0xFFFF, q.query)
		if err != nil {
			t.Fatalf("exchange: %v", err)
		}
		if !bytes.Equal(got, attrs) {
			t.Errorf("attributes = %x, want %x", got, attrs)
		}
		if len(q.requests) != 2 {
			t.Fatalf("requests = %d, want 2", len(q.requests))
		}
		if !bytes.HasSuffix(q.requests[1], []byte{0x02, 0x00, 0x01}) {
			t.Errorf("second request lacks the continuation state: %x", q.requests[1])
		}
		channel, found, err := RFCOMMChannel(got)
		if err != nil || !found || channel != 4 {
			t.Errorf("RFCOMMChannel = (%d, %v, %v), want (4, true, nil)", channel, found, err)
		}
	})

	t.Run("looping continuation", func(t *testing.T) {
		q := &fakeQuery{}
		for range MaxContinuations + 1 {
			q.responses = append(q.responses, responsePDU(1, 0, nil, []byte{0xAA}))
		}
		_, err := ServiceSearchAttributeExchange(1, uuid, 0xFFFF, q.query)
		if !errors.Is(err, ErrContinuation) {
			t.Fatalf("error = %v, want ErrContinuation", err)
		}
		if want := MaxContinuations + 1; len(q.requests) != want {
			t.Errorf("requests = %d, want %d", len(q.requests), want)
		}
	})

	t.Run("wrong transaction id", func(t *testing.T) {
		q := &fakeQuery{responses: [][]byte{validResponse(2, 4)}}
		if _, err := ServiceSearchAttributeExchange(1, uuid, 0xFFFF, q.query); !errors.Is(err, ErrTransaction) {
			t.Fatalf("error = %v, want ErrTransaction", err)
		}
	})

	t.Run("query error", func(t *testing.T) {
		sentinel := errors.New("l2cap closed")
		q := &fakeQuery{err: sentinel}
		if _, err := ServiceSearchAttributeExchange(1, uuid, 0xFFFF, q.query); !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want %v", err, sentinel)
		}
	})

	t.Run("nil query", func(t *testing.T) {
		if _, err := ServiceSearchAttributeExchange(1, uuid, 0xFFFF, nil); err == nil {
			t.Fatal("expected an error")
		}
	})

	t.Run("attributes exceed the total cap", func(t *testing.T) {
		big := make([]byte, MaxResponseBytes/2+1)
		q := &fakeQuery{responses: [][]byte{
			responsePDU(1, uint16(len(big)), big, []byte{0x01}),
			responsePDU(1, uint16(len(big)), big, nil),
		}}
		if _, err := ServiceSearchAttributeExchange(1, uuid, 0xFFFF, q.query); !errors.Is(err, ErrMalformed) {
			t.Fatalf("error = %v, want ErrMalformed", err)
		}
	})
}

func FuzzDecodeServiceSearchAttributeResponse(f *testing.F) {
	f.Add(validResponse(1, 4))
	f.Add([]byte{})
	f.Add([]byte{PDUIDServiceSearchAttributeResponse})
	f.Add(responsePDU(1, 4, []byte{0x35, 0x02, 0x09, 0x04}, []byte{0xAA}))

	f.Fuzz(func(t *testing.T, data []byte) {
		response, err := DecodeServiceSearchAttributeResponse(data)
		if err == nil {
			if len(response.Attributes) > MaxResponseBytes {
				t.Fatalf("attributes exceed the cap: %d", len(response.Attributes))
			}
			if len(response.ContinuationState) > MaxContinuationBytes {
				t.Fatalf("continuation exceeds the cap: %d", len(response.ContinuationState))
			}
			_, _, _ = RFCOMMChannel(response.Attributes)
		}
		// Exercise the element decoder on arbitrary input too, not only
		// on the rare inputs that decode as a full response.
		_, _, _ = RFCOMMChannel(data)
	})
}

func TestBrowseServicesRequest(t *testing.T) {
	got, err := BrowseServicesRequest(0x1234, 0xFFFF, nil)
	if err != nil {
		t.Fatalf("BrowseServicesRequest: %v", err)
	}
	// Hand-derived from the SDP spec: SSAR request (0x06), transaction id,
	// parameter length 16, ServiceSearchPattern [0x1002],
	// MaximumAttributeByteCount 0xFFFF, AttributeIDList [0x0001, 0x0004],
	// empty continuation state.
	want := []byte{
		0x06, 0x12, 0x34, 0x00, 0x10,
		0x35, 0x03, 0x19, 0x10, 0x02,
		0xFF, 0xFF,
		0x35, 0x06, 0x09, 0x00, 0x01, 0x09, 0x00, 0x04,
		0x00,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("request = % x\nwant      % x", got, want)
	}
	withContinuation, err := BrowseServicesRequest(0x1234, 0xFFFF, []byte{0x00, 0x2A})
	if err != nil {
		t.Fatalf("BrowseServicesRequest continuation: %v", err)
	}
	if !bytes.HasSuffix(withContinuation, []byte{0x02, 0x00, 0x2A}) {
		t.Fatalf("continuation not encoded: % x", withContinuation)
	}
}

// kdeRecord builds one SDP record with a ServiceClassIDList holding the KDE
// Connect UUID and a ProtocolDescriptorList with the given RFCOMM channel.
func kdeRecord(t *testing.T, channel uint8) []byte {
	t.Helper()
	uuid := testServiceUUID(t)
	return sequence(
		attr(AttributeIDServiceClassIDList, sequence(uuidElement(uuid[:]...))),
		attr(AttributeIDProtocolDescriptorList, protocolDescriptorList(channel)),
	)
}

func TestRecordDecoderFindRFCOMMService(t *testing.T) {
	t.Run("split across responses", func(t *testing.T) {
		stream := sequence(kdeRecord(t, 4))
		half := len(stream) / 2
		decoder := &RecordDecoder{}
		if err := decoder.Feed(stream[:half]); err != nil {
			t.Fatalf("feed: %v", err)
		}
		if _, ok, err := decoder.Next(); ok || err != nil {
			t.Fatalf("partial record decoded early: ok=%t err=%v", ok, err)
		}
		if err := decoder.Feed(stream[half:]); err != nil {
			t.Fatalf("feed: %v", err)
		}
		channel, err := decoder.FindRFCOMMService(testServiceUUID(t))
		if err != nil || channel != 4 {
			t.Fatalf("FindRFCOMMService = (%d, %v), want (4, nil)", channel, err)
		}
	})

	t.Run("no matching service", func(t *testing.T) {
		decoder := &RecordDecoder{}
		if err := decoder.Feed(sequence(kdeRecord(t, 4))); err != nil {
			t.Fatalf("feed: %v", err)
		}
		var other [16]byte
		other[0] = 0xFF
		if _, err := decoder.FindRFCOMMService(other); !errors.Is(err, ErrNoService) {
			t.Fatalf("FindRFCOMMService = %v, want ErrNoService", err)
		}
	})

	t.Run("ambiguous channels", func(t *testing.T) {
		decoder := &RecordDecoder{}
		if err := decoder.Feed(sequence(kdeRecord(t, 4), kdeRecord(t, 5))); err != nil {
			t.Fatalf("feed: %v", err)
		}
		if _, err := decoder.FindRFCOMMService(testServiceUUID(t)); !errors.Is(err, ErrAmbiguousService) {
			t.Fatalf("FindRFCOMMService = %v, want ErrAmbiguousService", err)
		}
	})

	t.Run("duplicate record same channel", func(t *testing.T) {
		decoder := &RecordDecoder{}
		if err := decoder.Feed(sequence(kdeRecord(t, 4), kdeRecord(t, 4))); err != nil {
			t.Fatalf("feed: %v", err)
		}
		channel, err := decoder.FindRFCOMMService(testServiceUUID(t))
		if err != nil || channel != 4 {
			t.Fatalf("FindRFCOMMService = (%d, %v), want (4, nil)", channel, err)
		}
	})

	t.Run("record without sequence header", func(t *testing.T) {
		decoder := &RecordDecoder{}
		if err := decoder.Feed([]byte{0x09, 0x00}); err != nil {
			t.Fatalf("feed: %v", err)
		}
		if _, _, err := decoder.Next(); !errors.Is(err, ErrMalformed) {
			t.Fatalf("Next = %v, want ErrMalformed", err)
		}
	})

	t.Run("oversized record header", func(t *testing.T) {
		decoder := &RecordDecoder{}
		// Outer header first, then a record header declaring more than the cap.
		if err := decoder.Feed([]byte{0x35, 0x03, hdr(elementSequence, 6), 0xFF, 0xFF}); err != nil {
			t.Fatalf("feed: %v", err)
		}
		if _, _, err := decoder.Next(); err == nil {
			t.Fatal("expected an error for a record longer than the response cap")
		}
	})

	t.Run("short 16-bit service uuid", func(t *testing.T) {
		// Base UUID 0x110B expanded to 128 bits must match the 16-bit element.
		var handset [16]byte
		handset[2], handset[3] = 0x11, 0x0B
		copy(handset[4:], bluetoothBaseSuffix[:])
		record := sequence(
			attr(AttributeIDServiceClassIDList, sequence(uuidElement(0x11, 0x0B))),
			attr(AttributeIDProtocolDescriptorList, protocolDescriptorList(7)),
		)
		decoder := &RecordDecoder{}
		if err := decoder.Feed(sequence(record)); err != nil {
			t.Fatalf("feed: %v", err)
		}
		channel, err := decoder.FindRFCOMMService(handset)
		if err != nil || channel != 7 {
			t.Fatalf("FindRFCOMMService = (%d, %v), want (7, nil)", channel, err)
		}
	})
}

func TestRecordDecoderRealReply(t *testing.T) {
	// Extracted from a real Android SDP reply to a PublicBrowseRoot browse:
	// the KDE Connect record's ServiceClassIDList and ProtocolDescriptorList
	// attributes, wrapped in the record and outer sequences. All other records,
	// names and addresses were removed. Channel 4 was the phone's live RFCOMM
	// channel in that capture.
	stream := []byte{
		0x36, 0x00, 0x32, // outer sequence, 50 bytes
		0x36, 0x00, 0x2F, // record sequence, 47 bytes
		0x09, 0x00, 0x00, 0x0A, 0x00, 0x01, 0x00, 0x0F, // ServiceRecordHandle 0x0001000F
		0x09, 0x00, 0x01, // attribute 0x0001
		0x35, 0x11, 0x1C, 0x18, 0x5F, 0x3D, 0xF4, 0x32, 0x68, 0x4E, 0x3F, 0x9F, 0xCA, 0xD4, 0xD5, 0x05, 0x99, 0x15, 0xBD,
		0x09, 0x00, 0x04, // attribute 0x0004
		0x35, 0x0C, 0x35, 0x03, 0x19, 0x01, 0x00, 0x35, 0x05, 0x19, 0x00, 0x03, 0x08, 0x04,
	}
	decoder := &RecordDecoder{}
	// Feed in fragments that split the outer header, the record header and an
	// attribute value.
	for _, fragment := range [][]byte{stream[:1], stream[1:7], stream[7:25], stream[25:]} {
		if err := decoder.Feed(fragment); err != nil {
			t.Fatalf("feed: %v", err)
		}
	}
	channel, err := decoder.FindRFCOMMService(testServiceUUID(t))
	if err != nil || channel != 4 {
		t.Fatalf("FindRFCOMMService = (%d, %v), want (4, nil)", channel, err)
	}
}
