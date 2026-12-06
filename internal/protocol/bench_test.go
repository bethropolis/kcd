package protocol

import (
	"bufio"
	"bytes"
	"testing"
)

var researchSmallPacket = []byte(`{"id":1,"type":"kdeconnect.ping","body":{}}` + "\n")

func BenchmarkResearchReadSmallPacket(b *testing.B) {
	data := bytes.Repeat(researchSmallPacket, 1<<16)
	br := bufio.NewReaderSize(bytes.NewReader(data), 4096)
	b.SetBytes(int64(len(researchSmallPacket)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt, err := ReadPacketBounded(br, MaxPacketSize)
		if err != nil {
			br.Reset(bytes.NewReader(data))
			pkt, err = ReadPacketBounded(br, MaxPacketSize)
			if err != nil {
				b.Fatal(err)
			}
		}
		ReleasePacket(pkt)
	}
}
