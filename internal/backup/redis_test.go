package backup

import (
	"bytes"
	"reflect"
	"testing"
)

func TestRedisRecordsRoundTrip(t *testing.T) {
	want := []redisRecord{
		{Key: "a", TTL: 0, Payload: []byte{0, 1, 2}},
		{Key: "with spaces and ünicode", TTL: 1500, Payload: []byte("value")},
		{Key: "", TTL: 0, Payload: []byte{}},
	}
	var buf bytes.Buffer
	i := 0
	err := writeRedisRecords(&buf, func() (redisRecord, bool, error) {
		if i == len(want) {
			return redisRecord{}, false, nil
		}
		i++
		return want[i-1], true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []redisRecord
	if err := readRedisRecords(bytes.NewReader(buf.Bytes()), func(r redisRecord) error {
		got = append(got, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRedisRecordsRefuseDamagedFiles(t *testing.T) {
	var buf bytes.Buffer
	writeRedisRecords(&buf, func() (redisRecord, bool, error) { return redisRecord{}, false, nil })
	if err := readRedisRecords(bytes.NewReader([]byte("not records")), func(redisRecord) error { return nil }); err == nil {
		t.Fatal("read a file that is not Redis records")
	}
	full := []byte(redisMagic + "\x00\x00\x00\x01k\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x05ab")
	if err := readRedisRecords(bytes.NewReader(full), func(redisRecord) error { return nil }); err == nil {
		t.Fatal("read a record cut short")
	}
}
