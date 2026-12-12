// Package sdp implements the Bluetooth Service Discovery Protocol wire subset
// needed to find the KDE Connect RFCOMM channel.
//
// It is platform-neutral and depends only on the standard library. The
// transport (L2CAP PSM 1) and the connection lifecycle live in the caller, so
// this package can be tested on any platform.
package sdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// SDP PDU identifiers used by the ServiceSearchAttribute exchange.
const (
	PDUIDErrorResponse                  uint8 = 0x01
	PDUIDServiceSearchAttributeRequest  uint8 = 0x06
	PDUIDServiceSearchAttributeResponse uint8 = 0x07
)

// AttributeIDProtocolDescriptorList is the SDP attribute holding a service's
// protocol stack (L2CAP, RFCOMM and their parameters).
const AttributeIDProtocolDescriptorList uint16 = 0x0004

// AttributeIDServiceClassIDList is the SDP attribute holding a service's class
// UUIDs; it identifies which service a record belongs to.
const AttributeIDServiceClassIDList uint16 = 0x0001

// UUID16PublicBrowseRoot is the 16-bit UUID of the public browse group. Every
// service registered for public browsing is reachable through it, which gives
// a search pattern that stacks answer without needing the service's own
// 128-bit UUID.
const UUID16PublicBrowseRoot uint16 = 0x1002

// uuid16RFCOMM is the protocol identifier of RFCOMM inside a
// ProtocolDescriptorList.
const uuid16RFCOMM uint16 = 0x0003

// Limits on sizes a peer controls. SDP responses are normally a few hundred
// bytes over an L2CAP MTU of 672, so these are far above any real response and
// exist to bound memory and recursion on malformed input.
const (
	// MaxResponseBytes caps one response PDU and the attribute bytes
	// collected across a continuation chain.
	MaxResponseBytes = 16 << 10
	// MaxElements caps the data elements decoded from one attribute list.
	MaxElements = 4096
	// MaxDepth caps data element nesting.
	MaxDepth = 16
	// MaxContinuationBytes caps the opaque continuation state; the SDP
	// specification limits it to 16 bytes.
	MaxContinuationBytes = 16
	// MaxContinuations caps follow-up requests after the first response.
	MaxContinuations = 8
)

// Errors returned for malformed or unexpected SDP input.
var (
	ErrMalformed    = errors.New("sdp: malformed PDU")
	ErrPDU          = errors.New("sdp: unexpected PDU id")
	ErrTransaction  = errors.New("sdp: transaction id mismatch")
	ErrContinuation = errors.New("sdp: continuation limit exceeded")
	// ErrPeerError reports an SDP ErrorResponse; the wrapped message carries
	// the peer's error code.
	ErrPeerError = errors.New("sdp: peer error response")
	// ErrNoService reports that no record matched the requested service UUID.
	ErrNoService = errors.New("sdp: service not found")
	// ErrAmbiguousService reports two matching records with different RFCOMM
	// channels; picking one would be a guess.
	ErrAmbiguousService = errors.New("sdp: multiple matching services with different channels")
)

// pduHeaderLen is PDU id (1) plus transaction id (2) plus parameter length (2).
const pduHeaderLen = 5

// SDP data element type descriptors, the high five bits of an element header.
// The values are fixed by the SDP specification (Nil, Unsigned Integer, Signed
// Integer, UUID, Text String, Boolean, Data Element Sequence, Data Element
// Sequence Alternative, URL).
const (
	elementNil uint8 = iota
	elementUint
	elementInt
	elementUUID
	elementText
	elementBool
	elementSequence
	elementSequenceAlt
	elementURL
)

// bluetoothBaseSuffix is bytes 4..15 of the Bluetooth base UUID
// 00000000-0000-1000-8000-00805F9B34FB. A 128-bit form of a short UUID keeps
// this suffix and puts the short value at the start.
var bluetoothBaseSuffix = [12]byte{0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0x80, 0x5f, 0x9b, 0x34, 0xfb}

// EncodeServiceSearchAttributeRequest builds an initial
// ServiceSearchAttributeRequest with an empty continuation state.
func EncodeServiceSearchAttributeRequest(txID uint16, serviceUUID [16]byte, maxAttrBytes uint16) ([]byte, error) {
	return ServiceSearchAttribute(txID, serviceUUID, maxAttrBytes, nil)
}

// ServiceSearchAttribute builds a ServiceSearchAttributeRequest for one
// 128-bit service UUID, requesting the ProtocolDescriptorList attribute.
//
// serviceUUID is in wire order (most significant octet first), as produced by
// hex-decoding the textual UUID. continuation is the opaque state from the
// previous response, or nil for the first request.
func ServiceSearchAttribute(txID uint16, serviceUUID [16]byte, maxAttrBytes uint16, continuation []byte) ([]byte, error) {
	uuid := append([]byte{elementHeader(elementUUID, 4)}, serviceUUID[:]...)
	attributeIDs := []byte{
		elementHeader(elementUint, 1),
		byte(AttributeIDProtocolDescriptorList >> 8), byte(AttributeIDProtocolDescriptorList),
	}
	return encodeRequest(txID, uuid, attributeIDs, maxAttrBytes, continuation)
}

// BrowseServicesRequest searches the public browse root and requests only the
// attributes needed to identify a service and find its RFCOMM channel. A full
// attribute range makes some Android stacks build oversized PBAP/MAP
// attributes ("exceeds SDP_MAX_ATTR_LEN") on every query; callers filter the
// returned records by service UUID.
func BrowseServicesRequest(txID uint16, maxAttrBytes uint16, continuation []byte) ([]byte, error) {
	uuid := []byte{
		elementHeader(elementUUID, 1),
		byte(UUID16PublicBrowseRoot >> 8), byte(UUID16PublicBrowseRoot & 0xFF),
	}
	attributeIDs := []byte{
		elementHeader(elementUint, 1),
		byte(AttributeIDServiceClassIDList >> 8), byte(AttributeIDServiceClassIDList & 0xFF),
		elementHeader(elementUint, 1),
		byte(AttributeIDProtocolDescriptorList >> 8), byte(AttributeIDProtocolDescriptorList & 0xFF),
	}
	return encodeRequest(txID, uuid, attributeIDs, maxAttrBytes, continuation)
}

// encodeRequest assembles one ServiceSearchAttributeRequest PDU from the
// contents of the ServiceSearchPattern (UUID data elements), the attribute ID
// list contents, and an opaque continuation state.
func encodeRequest(txID uint16, uuidList, attributeIDs []byte, maxAttrBytes uint16, continuation []byte) ([]byte, error) {
	if len(continuation) > MaxContinuationBytes {
		return nil, fmt.Errorf("%w: continuation state of %d bytes exceeds %d", ErrMalformed, len(continuation), MaxContinuationBytes)
	}
	if len(uuidList) > 0xFFFF || len(attributeIDs) > 0xFFFF {
		return nil, fmt.Errorf("%w: request element list exceeds the 16-bit length field", ErrMalformed)
	}
	pattern := sequenceElement(uuidList)
	attributes := sequenceElement(attributeIDs)
	params := make([]byte, 0, len(pattern)+len(attributes)+3+len(continuation))
	params = append(params, pattern...)
	params = binary.BigEndian.AppendUint16(params, maxAttrBytes)
	params = append(params, attributes...)
	// ContinuationState is a length-prefixed opaque byte array, not a data
	// element.
	params = append(params, byte(len(continuation)))
	params = append(params, continuation...)

	pdu := make([]byte, pduHeaderLen, pduHeaderLen+len(params))
	pdu[0] = PDUIDServiceSearchAttributeRequest
	binary.BigEndian.PutUint16(pdu[1:3], txID)
	binary.BigEndian.PutUint16(pdu[3:5], uint16(len(params)))
	return append(pdu, params...), nil
}

// sequenceElement wraps body in a sequence header, using the one-byte length
// form while it fits and the two-byte form beyond it.
func sequenceElement(body []byte) []byte {
	if len(body) > 0xFF {
		out := []byte{elementHeader(elementSequence, 6)}
		out = binary.BigEndian.AppendUint16(out, uint16(len(body)))
		return append(out, body...)
	}
	return append([]byte{elementHeader(elementSequence, 5), byte(len(body))}, body...)
}

// Response is a decoded ServiceSearchAttributeResponse.
type Response struct {
	// TransactionID is echoed from the request; the caller must match it
	// before trusting the response.
	TransactionID uint16
	// Attributes is this PDU's attribute list (AttributeListByteCount bytes).
	Attributes []byte
	// ContinuationState is empty when the response is complete.
	ContinuationState []byte
}

// DecodeServiceSearchAttributeResponse decodes one response PDU.
func DecodeServiceSearchAttributeResponse(pdu []byte) (Response, error) {
	var response Response
	if len(pdu) > MaxResponseBytes {
		return response, fmt.Errorf("%w: response of %d bytes exceeds %d", ErrMalformed, len(pdu), MaxResponseBytes)
	}
	if len(pdu) < pduHeaderLen {
		return response, fmt.Errorf("%w: response of %d bytes is shorter than the %d-byte header", ErrMalformed, len(pdu), pduHeaderLen)
	}
	response.TransactionID = binary.BigEndian.Uint16(pdu[1:3])
	paramLen := int(binary.BigEndian.Uint16(pdu[3:5]))
	if len(pdu) != pduHeaderLen+paramLen {
		return response, fmt.Errorf("%w: parameter length %d does not match %d remaining bytes", ErrMalformed, paramLen, len(pdu)-pduHeaderLen)
	}
	params := pdu[pduHeaderLen:]
	if pdu[0] == PDUIDErrorResponse {
		if len(params) < 2 {
			return response, fmt.Errorf("%w: error response is truncated", ErrMalformed)
		}
		return response, fmt.Errorf("%w: error code 0x%04x", ErrPeerError, binary.BigEndian.Uint16(params[0:2]))
	}
	if pdu[0] != PDUIDServiceSearchAttributeResponse {
		return response, fmt.Errorf("%w: got 0x%02x, want 0x%02x", ErrPDU, pdu[0], PDUIDServiceSearchAttributeResponse)
	}
	if len(params) < 2 {
		return response, fmt.Errorf("%w: response parameters are truncated", ErrMalformed)
	}
	// The ServiceSearchAttributeResponse carries one 16-bit attribute list byte
	// count (the bytes in this PDU), then the list, then continuation state;
	// there is no separate total field (AOSP sdp_server.cc builds it this way).
	current := int(binary.BigEndian.Uint16(params[0:2]))
	if current > MaxResponseBytes {
		return response, fmt.Errorf("%w: attribute list of %d bytes exceeds %d", ErrMalformed, current, MaxResponseBytes)
	}
	rest := params[2:]
	if len(rest) < current+1 {
		return response, fmt.Errorf("%w: attribute list of %d bytes is truncated", ErrMalformed, current)
	}
	response.Attributes = append([]byte(nil), rest[:current]...)
	continuationLen := int(rest[current])
	if continuationLen > MaxContinuationBytes {
		return response, fmt.Errorf("%w: continuation state of %d bytes exceeds %d", ErrMalformed, continuationLen, MaxContinuationBytes)
	}
	if len(rest) != current+1+continuationLen {
		return response, fmt.Errorf("%w: continuation state of %d bytes does not match the remaining %d bytes", ErrMalformed, continuationLen, len(rest)-current-1)
	}
	response.ContinuationState = append([]byte(nil), rest[current+1:]...)
	return response, nil
}

// dataElement is a decoded SDP data element. value holds the raw bytes of a
// numeric, UUID, text or URL value; seq holds the children of a sequence.
type dataElement struct {
	typ   uint8
	value []byte
	seq   []dataElement
}

// elementHeader builds a data element header from its type and size
// descriptor.
func elementHeader(typ, sizeDesc uint8) byte {
	return typ<<3 | sizeDesc
}

// parseElement decodes one data element from data and returns it with the
// unconsumed remainder. depth and elements bound recursion and allocation.
func parseElement(data []byte, depth int, elements *int) (dataElement, []byte, error) {
	var elem dataElement
	if depth > MaxDepth {
		return elem, nil, fmt.Errorf("%w: nesting deeper than %d", ErrMalformed, MaxDepth)
	}
	if len(data) == 0 {
		return elem, nil, fmt.Errorf("%w: missing data element header", ErrMalformed)
	}
	*elements = *elements + 1
	if *elements > MaxElements {
		return elem, nil, fmt.Errorf("%w: more than %d data elements", ErrMalformed, MaxElements)
	}
	header := data[0]
	elem.typ = header >> 3
	sizeDesc := header & 0x07
	rest := data[1:]

	var size uint64
	switch sizeDesc {
	case 0:
		size = 1
	case 1:
		size = 2
	case 2:
		size = 4
	case 3:
		size = 8
	case 4:
		size = 16
	default: // 5, 6, 7: 1, 2 or 4 bytes of length follow.
		n := 1 << (sizeDesc - 5)
		if len(rest) < n {
			return elem, nil, fmt.Errorf("%w: truncated data element length", ErrMalformed)
		}
		for _, b := range rest[:n] {
			size = size<<8 | uint64(b)
		}
		rest = rest[n:]
	}

	switch elem.typ {
	case elementNil:
		if sizeDesc != 0 {
			return elem, nil, fmt.Errorf("%w: nil data element with size descriptor %d", ErrMalformed, sizeDesc)
		}
		return elem, rest, nil
	case elementSequence, elementSequenceAlt:
		if size > uint64(len(rest)) {
			return elem, nil, fmt.Errorf("%w: sequence length %d exceeds the %d remaining bytes", ErrMalformed, size, len(rest))
		}
		content := rest[:size]
		rest = rest[size:]
		for len(content) > 0 {
			child, remaining, err := parseElement(content, depth+1, elements)
			if err != nil {
				return elem, nil, err
			}
			elem.seq = append(elem.seq, child)
			content = remaining
		}
		return elem, rest, nil
	case elementUint, elementInt:
		if size != 1 && size != 2 && size != 4 && size != 8 && size != 16 {
			return elem, nil, fmt.Errorf("%w: integer of %d bytes", ErrMalformed, size)
		}
		if size > uint64(len(rest)) {
			return elem, nil, fmt.Errorf("%w: integer of %d bytes exceeds the %d remaining bytes", ErrMalformed, size, len(rest))
		}
		elem.value = append([]byte(nil), rest[:size]...)
		return elem, rest[size:], nil
	case elementBool:
		if sizeDesc != 0 || len(rest) < 1 {
			return elem, nil, fmt.Errorf("%w: boolean must be one byte", ErrMalformed)
		}
		elem.value = append([]byte(nil), rest[0])
		return elem, rest[1:], nil
	case elementUUID:
		if size != 2 && size != 4 && size != 16 {
			return elem, nil, fmt.Errorf("%w: UUID of %d bytes", ErrMalformed, size)
		}
		if size > uint64(len(rest)) {
			return elem, nil, fmt.Errorf("%w: UUID of %d bytes exceeds the %d remaining bytes", ErrMalformed, size, len(rest))
		}
		elem.value = append([]byte(nil), rest[:size]...)
		return elem, rest[size:], nil
	case elementText, elementURL:
		if size > uint64(len(rest)) {
			return elem, nil, fmt.Errorf("%w: text of %d bytes exceeds the %d remaining bytes", ErrMalformed, size, len(rest))
		}
		elem.value = append([]byte(nil), rest[:size]...)
		return elem, rest[size:], nil
	default:
		return elem, nil, fmt.Errorf("%w: unsupported data element type %d", ErrMalformed, elem.typ)
	}
}

// attribute is one AttributeID and its value from an attribute list.
type attribute struct {
	id    uint16
	value dataElement
}

// parseAttributeList decodes the AttributeID/attribute-value pairs of an
// attribute list. Attribute IDs are encoded as unsigned-integer data elements.
func parseAttributeList(data []byte) ([]attribute, error) {
	var attributes []attribute
	elements := 0
	for len(data) > 0 {
		idElement, rest, err := parseElement(data, 0, &elements)
		if err != nil {
			return nil, fmt.Errorf("sdp: attribute id: %w", err)
		}
		id, ok := attributeID(idElement)
		if !ok {
			return nil, fmt.Errorf("%w: attribute id is not a 16-bit unsigned integer", ErrMalformed)
		}
		value, rest, err := parseElement(rest, 0, &elements)
		if err != nil {
			return nil, fmt.Errorf("sdp: attribute 0x%04x: %w", id, err)
		}
		attributes = append(attributes, attribute{id: id, value: value})
		data = rest
	}
	return attributes, nil
}

// attributeID reads a 16-bit attribute ID data element.
func attributeID(elem dataElement) (uint16, bool) {
	if elem.typ != elementUint || len(elem.value) != 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(elem.value), true
}

// RFCOMMChannel extracts the RFCOMM channel from a ProtocolDescriptorList in
// an attribute list. It reports false when the list has no RFCOMM protocol,
// and an error when the descriptor is present but malformed or the channel is
// outside the RFCOMM range 1..30.
func RFCOMMChannel(attributes []byte) (uint8, bool, error) {
	attrs, err := parseAttributeList(attributes)
	if err != nil {
		return 0, false, err
	}
	for _, attr := range attrs {
		if attr.id != AttributeIDProtocolDescriptorList {
			continue
		}
		if attr.value.typ != elementSequence && attr.value.typ != elementSequenceAlt {
			return 0, false, fmt.Errorf("%w: protocol descriptor list is not a sequence", ErrMalformed)
		}
		channel, ok, err := rfcommChannel(attr.value.seq)
		if err != nil {
			return 0, false, err
		}
		if ok {
			return channel, true, nil
		}
	}
	return 0, false, nil
}

// rfcommChannel walks the protocol descriptors of a ProtocolDescriptorList.
// Each descriptor is a sequence whose first element is the protocol UUID and
// whose remaining elements are protocol parameters.
func rfcommChannel(descriptors []dataElement) (uint8, bool, error) {
	for _, descriptor := range descriptors {
		if descriptor.typ != elementSequence && descriptor.typ != elementSequenceAlt {
			return 0, false, fmt.Errorf("%w: protocol descriptor is not a sequence", ErrMalformed)
		}
		if len(descriptor.seq) == 0 {
			return 0, false, fmt.Errorf("%w: empty protocol descriptor", ErrMalformed)
		}
		protocol, ok := uuid16(descriptor.seq[0])
		if !ok {
			return 0, false, fmt.Errorf("%w: protocol identifier is not a short UUID", ErrMalformed)
		}
		if protocol != uuid16RFCOMM {
			continue
		}
		if len(descriptor.seq) < 2 {
			return 0, false, fmt.Errorf("%w: RFCOMM descriptor has no channel parameter", ErrMalformed)
		}
		param := descriptor.seq[1]
		if param.typ != elementUint || len(param.value) != 1 {
			return 0, false, fmt.Errorf("%w: RFCOMM channel is not a uint8", ErrMalformed)
		}
		channel := param.value[0]
		if channel == 0 || channel > 30 {
			return 0, false, fmt.Errorf("%w: RFCOMM channel %d is outside 1..30", ErrMalformed, channel)
		}
		return channel, true, nil
	}
	return 0, false, nil
}

// uuid16 returns the 16-bit value of a UUID element in its 16-, 32- or
// Bluetooth-base 128-bit form.
func uuid16(elem dataElement) (uint16, bool) {
	if elem.typ != elementUUID {
		return 0, false
	}
	switch len(elem.value) {
	case 2:
		return binary.BigEndian.Uint16(elem.value), true
	case 4:
		if binary.BigEndian.Uint16(elem.value[:2]) != 0 {
			return 0, false
		}
		return binary.BigEndian.Uint16(elem.value[2:]), true
	case 16:
		if elem.value[0] != 0 || elem.value[1] != 0 {
			return 0, false
		}
		if !bytes.Equal(elem.value[4:], bluetoothBaseSuffix[:]) {
			return 0, false
		}
		return binary.BigEndian.Uint16(elem.value[2:4]), true
	default:
		return 0, false
	}
}

// Query sends one encoded SDP request and returns one response PDU.
type Query func(request []byte) ([]byte, error)

// ServiceSearchAttributeExchange performs a complete ServiceSearchAttribute
// exchange, following the response continuation state at most MaxContinuations
// times, and returns the concatenated attribute lists of every response.
func ServiceSearchAttributeExchange(txID uint16, serviceUUID [16]byte, maxAttrBytes uint16, query Query) ([]byte, error) {
	if query == nil {
		return nil, errors.New("sdp: nil query function")
	}
	var attributes []byte
	var continuation []byte
	for followUp := 0; ; followUp++ {
		request, err := ServiceSearchAttribute(txID, serviceUUID, maxAttrBytes, continuation)
		if err != nil {
			return nil, err
		}
		pdu, err := query(request)
		if err != nil {
			return nil, fmt.Errorf("sdp: query: %w", err)
		}
		response, err := DecodeServiceSearchAttributeResponse(pdu)
		if err != nil {
			return nil, err
		}
		if response.TransactionID != txID {
			return nil, fmt.Errorf("%w: response has %d, request had %d", ErrTransaction, response.TransactionID, txID)
		}
		if len(attributes)+len(response.Attributes) > MaxResponseBytes {
			return nil, fmt.Errorf("%w: attribute list exceeds %d bytes", ErrMalformed, MaxResponseBytes)
		}
		attributes = append(attributes, response.Attributes...)
		if len(response.ContinuationState) == 0 {
			return attributes, nil
		}
		if followUp >= MaxContinuations {
			return nil, fmt.Errorf("%w: more than %d continuation states", ErrContinuation, MaxContinuations)
		}
		continuation = response.ContinuationState
	}
}

// Record is one service record decoded from a ServiceSearchAttributeResponse
// attribute list.
type Record struct {
	attributes map[uint16]dataElement
}

// HasServiceUUID reports whether the record's ServiceClassIDList contains
// uuid. Short UUID forms are expanded against the Bluetooth base UUID before
// comparison.
func (r Record) HasServiceUUID(uuid [16]byte) bool {
	value, ok := r.attributes[AttributeIDServiceClassIDList]
	if !ok || (value.typ != elementSequence && value.typ != elementSequenceAlt) {
		return false
	}
	for _, child := range value.seq {
		if expanded, ok := uuid128(child); ok && expanded == uuid {
			return true
		}
	}
	return false
}

// RFCOMMChannel returns the record's RFCOMM channel from its
// ProtocolDescriptorList. found is false when the record has no RFCOMM
// protocol.
func (r Record) RFCOMMChannel() (channel uint8, found bool, err error) {
	value, ok := r.attributes[AttributeIDProtocolDescriptorList]
	if !ok {
		return 0, false, nil
	}
	if value.typ != elementSequence && value.typ != elementSequenceAlt {
		return 0, false, fmt.Errorf("%w: protocol descriptor list is not a sequence", ErrMalformed)
	}
	return rfcommChannel(value.seq)
}

// RecordDecoder incrementally decodes records from the attribute list stream
// of one or more ServiceSearchAttributeResponse PDUs. The stream starts with
// one outer sequence that spans every record and continuation; each record
// inside it is its own sequence. A continuation can split the stream anywhere,
// so bytes are buffered until a whole record is present.
type RecordDecoder struct {
	buf   []byte
	outer bool
}

// Feed appends one response's attribute list bytes.
func (d *RecordDecoder) Feed(attributes []byte) error {
	if len(d.buf)+len(attributes) > MaxResponseBytes {
		return fmt.Errorf("%w: attribute stream exceeds %d bytes", ErrMalformed, MaxResponseBytes)
	}
	d.buf = append(d.buf, attributes...)
	return nil
}

// Next returns the next complete record. ok is false when the buffered bytes
// do not yet hold a whole record and more must be fed.
func (d *RecordDecoder) Next() (record Record, ok bool, err error) {
	if !d.outer {
		consumed, err := consumeOuterSequence(d.buf)
		if err != nil {
			return Record{}, false, err
		}
		if consumed == 0 {
			return Record{}, false, nil
		}
		d.buf = d.buf[consumed:]
		d.outer = true
	}
	if len(d.buf) == 0 {
		return Record{}, false, nil
	}
	header := d.buf[0]
	typ := header >> 3
	if typ != elementSequence && typ != elementSequenceAlt {
		return Record{}, false, fmt.Errorf("%w: record header type %d is not a sequence", ErrMalformed, typ)
	}
	sizeDesc := header & 7
	var headerLen int
	var size uint64
	switch sizeDesc {
	case 5:
		if len(d.buf) < 2 {
			return Record{}, false, nil
		}
		headerLen, size = 2, uint64(d.buf[1])
	case 6:
		if len(d.buf) < 3 {
			return Record{}, false, nil
		}
		headerLen, size = 3, uint64(binary.BigEndian.Uint16(d.buf[1:3]))
	case 7:
		if len(d.buf) < 5 {
			return Record{}, false, nil
		}
		headerLen, size = 5, uint64(binary.BigEndian.Uint32(d.buf[1:5]))
	default:
		fixed := [...]int{1, 2, 4, 8, 16}
		headerLen, size = 1, uint64(fixed[sizeDesc])
	}
	if size > MaxResponseBytes {
		return Record{}, false, fmt.Errorf("%w: record of %d bytes exceeds %d", ErrMalformed, size, MaxResponseBytes)
	}
	if uint64(len(d.buf)-headerLen) < size {
		return Record{}, false, nil
	}
	content := d.buf[headerLen : headerLen+int(size)]
	record, err = parseRecord(content)
	if err != nil {
		return Record{}, false, err
	}
	// Shift only after parsing: the copy would overwrite the content slice.
	d.buf = append(d.buf[:0], d.buf[headerLen+int(size):]...)
	return record, true, nil
}

// ServiceRecordHandle returns the record's 0x0000 attribute. Handles increase
// as records are registered, so they identify which duplicate is newest.
func (r Record) ServiceRecordHandle() (uint32, bool) {
	value, ok := r.attributes[0x0000]
	if !ok || value.typ != elementUint || len(value.value) != 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(value.value), true
}

// FindRFCOMMService drains every complete buffered record and returns the
// RFCOMM channel of the record whose ServiceClassIDList contains serviceUUID.
func (d *RecordDecoder) FindRFCOMMService(serviceUUID [16]byte) (uint8, error) {
	var channel uint8
	found := false
	var matches []string
	for {
		record, ok, err := d.Next()
		if err != nil {
			return 0, err
		}
		if !ok {
			break
		}
		if !record.HasServiceUUID(serviceUUID) {
			continue
		}
		value, ok, err := record.RFCOMMChannel()
		if err != nil {
			return 0, err
		}
		if !ok {
			continue
		}
		handle, hasHandle := record.ServiceRecordHandle()
		if hasHandle {
			matches = append(matches, fmt.Sprintf("channel %d (handle 0x%08X)", value, handle))
		} else {
			matches = append(matches, fmt.Sprintf("channel %d", value))
		}
		if found && value != channel {
			return 0, fmt.Errorf("%w: %s", ErrAmbiguousService, strings.Join(matches, ", "))
		}
		channel = value
		found = true
	}
	if !found {
		return 0, ErrNoService
	}
	return channel, nil
}

// parseRecord decodes the attribute ID/value pairs of one record.
func parseRecord(content []byte) (Record, error) {
	record := Record{attributes: make(map[uint16]dataElement)}
	elements := 0
	for len(content) > 0 {
		idElement, rest, err := parseElement(content, 0, &elements)
		if err != nil {
			return Record{}, fmt.Errorf("sdp: record attribute id: %w", err)
		}
		id, ok := attributeID(idElement)
		if !ok {
			return Record{}, fmt.Errorf("%w: record attribute id is not a 16-bit unsigned integer", ErrMalformed)
		}
		value, rest, err := parseElement(rest, 0, &elements)
		if err != nil {
			return Record{}, fmt.Errorf("sdp: record attribute 0x%04x: %w", id, err)
		}
		record.attributes[id] = value
		content = rest
	}
	return record, nil
}

// uuid128 expands a UUID element to its 128-bit form using the Bluetooth base
// UUID for the 16- and 32-bit forms.
func uuid128(elem dataElement) ([16]byte, bool) {
	var out [16]byte
	if elem.typ != elementUUID {
		return out, false
	}
	switch len(elem.value) {
	case 2:
		copy(out[2:4], elem.value)
	case 4:
		copy(out[0:4], elem.value)
	case 16:
		copy(out[:], elem.value)
		return out, true
	default:
		return out, false
	}
	copy(out[4:], bluetoothBaseSuffix[:])
	return out, true
}

// consumeOuterSequence reads the header of the attribute-list-level sequence,
// which spans every record and continuation. It returns the header length, or
// zero when more bytes are needed. The declared length is deliberately not
// waited for: the continuation state marks the end of the exchange, and the
// full list can exceed any single buffer.
func consumeOuterSequence(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	header := buf[0]
	typ := header >> 3
	if typ != elementSequence && typ != elementSequenceAlt {
		return 0, fmt.Errorf("%w: attribute list header type %d is not a sequence", ErrMalformed, typ)
	}
	switch header & 7 {
	case 5:
		if len(buf) < 2 {
			return 0, nil
		}
		return 2, nil
	case 6:
		if len(buf) < 3 {
			return 0, nil
		}
		return 3, nil
	case 7:
		if len(buf) < 5 {
			return 0, nil
		}
		return 5, nil
	default:
		return 0, fmt.Errorf("%w: attribute list header uses a fixed length", ErrMalformed)
	}
}
