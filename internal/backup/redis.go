package backup

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/redis/go-redis/v9"
)

// An App's Redis database is captured on its own, not as the shared Valkey
// server's whole snapshot, so one App can be restored without touching the
// others (see docs/adr/0008-valkey-serves-apps-redis-databases.md). Each
// key is written with DUMP, Valkey's own serialisation of its value, and
// its remaining time to live, and is restored with RESTORE.

// redisMagic starts every file of Redis records.
const redisMagic = "OLLINONE-REDIS-RECORDS-1\n"

// redisRecord is one key: its name, the milliseconds it has left to live
// (0 for none) and its DUMP payload.
type redisRecord struct {
	Key     string
	TTL     int64
	Payload []byte
}

// writeRedisRecords writes the records in their file format.
func writeRedisRecords(w io.Writer, next func() (redisRecord, bool, error)) error {
	bw := bufio.NewWriter(w)
	if _, err := bw.WriteString(redisMagic); err != nil {
		return err
	}
	for {
		r, ok, err := next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		if err := writeBytes(bw, []byte(r.Key)); err != nil {
			return err
		}
		if err := binary.Write(bw, binary.BigEndian, r.TTL); err != nil {
			return err
		}
		if err := writeBytes(bw, r.Payload); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func writeBytes(w io.Writer, b []byte) error {
	if err := binary.Write(w, binary.BigEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

// readRedisRecords reads records from their file format, calling each for
// every one.
func readRedisRecords(r io.Reader, each func(redisRecord) error) error {
	br := bufio.NewReader(r)
	magic := make([]byte, len(redisMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != redisMagic {
		return errors.New("backup: not a file of Redis records")
	}
	for {
		key, err := readBytes(br)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var rec redisRecord
		rec.Key = string(key)
		if err := binary.Read(br, binary.BigEndian, &rec.TTL); err != nil {
			return fmt.Errorf("backup: Redis records cut short: %w", err)
		}
		if rec.Payload, err = readBytes(br); err != nil {
			return fmt.Errorf("backup: Redis records cut short: %w", err)
		}
		if err := each(rec); err != nil {
			return err
		}
	}
}

// maxRedisValue bounds one record's parts, so a damaged file cannot make
// the Hub allocate gigabytes. Valkey's own limit on a value is 512 MB.
const maxRedisValue = 512 << 20

func readBytes(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if n > maxRedisValue {
		return nil, fmt.Errorf("backup: Redis record of %d bytes is too long", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

// dumpRedis writes every key of the Redis database index to w.
func dumpRedis(ctx context.Context, valkey *redis.Client, index int, w io.Writer) error {
	conn := valkey.Conn()
	defer conn.Close()
	if err := conn.Select(ctx, index).Err(); err != nil {
		return err
	}
	var cursor uint64
	var batch []string
	done := false
	next := func() (redisRecord, bool, error) {
		for {
			for len(batch) > 0 {
				key := batch[0]
				batch = batch[1:]
				payload, err := conn.Dump(ctx, key).Result()
				if errors.Is(err, redis.Nil) {
					continue // the key went meanwhile
				}
				if err != nil {
					return redisRecord{}, false, err
				}
				ttl, err := conn.PTTL(ctx, key).Result()
				if err != nil {
					return redisRecord{}, false, err
				}
				rec := redisRecord{Key: key, Payload: []byte(payload)}
				if ttl > 0 {
					rec.TTL = ttl.Milliseconds()
				}
				return rec, true, nil
			}
			if done {
				return redisRecord{}, false, nil
			}
			keys, c, err := conn.Scan(ctx, cursor, "", 1000).Result()
			if err != nil {
				return redisRecord{}, false, err
			}
			batch, cursor = keys, c
			done = cursor == 0
		}
	}
	return writeRedisRecords(w, next)
}

// restoreRedis empties the Redis database index and fills it with the
// records in r.
func restoreRedis(ctx context.Context, valkey *redis.Client, index int, r io.Reader) error {
	conn := valkey.Conn()
	defer conn.Close()
	if err := conn.Select(ctx, index).Err(); err != nil {
		return err
	}
	if err := conn.FlushDB(ctx).Err(); err != nil {
		return err
	}
	return readRedisRecords(r, func(rec redisRecord) error {
		return conn.Do(ctx, "RESTORE", rec.Key, rec.TTL, rec.Payload, "REPLACE").Err()
	})
}
