package backup

import (
	"errors"
	"maps"
	"testing"
)

func TestDestinationSettingsAreCheckedAndTidied(t *testing.T) {
	folders := []string{"/media", "/mnt"}
	good := []struct {
		name string
		in   DestinationSettings
		want DestinationSettings
	}{
		{External, DestinationSettings{Kind: KindFolder, Path: "/mnt/usb"}, DestinationSettings{Kind: KindFolder, Path: "/mnt/usb"}},
		{External, DestinationSettings{Kind: KindDrive, Label: " My Backups ", Filesystem: "exfat"},
			DestinationSettings{Kind: KindDrive, Label: "My Backups", Filesystem: "exfat"}},
		{External, DestinationSettings{Kind: KindNFS, Server: "nas.lan", Share: "/srv/backups"},
			DestinationSettings{Kind: KindNFS, Server: "nas.lan", Share: "/srv/backups"}},
		{External, DestinationSettings{Kind: KindSMB, Server: "192.168.1.20", Share: "/backups/", Username: "ana", Endpoint: "ignored"},
			DestinationSettings{Kind: KindSMB, Server: "192.168.1.20", Share: "backups", Username: "ana"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://s3.us-west-004.backblazeb2.com/", Bucket: "my-hub", AccessKeyID: "K004"},
			DestinationSettings{Kind: KindS3, Endpoint: "https://s3.us-west-004.backblazeb2.com", Bucket: "my-hub", Prefix: "ollinone", AccessKeyID: "K004"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "http://s3:9000", Bucket: "hub", Prefix: "/home/hub/", Region: "us-east-1", AccessKeyID: "k"},
			DestinationSettings{Kind: KindS3, Endpoint: "http://s3:9000", Bucket: "hub", Prefix: "home/hub", Region: "us-east-1", AccessKeyID: "k"}},
	}
	for _, c := range good {
		got, err := c.in.validate(c.name, folders)
		if err != nil || got != c.want {
			t.Errorf("validate(%s, %+v) = %+v, %v; want %+v", c.name, c.in, got, err, c.want)
		}
	}

	bad := []struct {
		name string
		in   DestinationSettings
	}{
		{External, DestinationSettings{Kind: KindS3}},
		{Bucket, DestinationSettings{Kind: KindFolder, Path: "/mnt/x"}},
		{External, DestinationSettings{Kind: KindFolder, Path: "/etc"}},
		{External, DestinationSettings{Kind: KindFolder, Path: "/mnt/../etc"}},
		{External, DestinationSettings{Kind: KindFolder, Path: "/mntx"}},
		{External, DestinationSettings{Kind: KindFolder, Path: "mnt/x"}},
		{External, DestinationSettings{Kind: KindFolder, Path: "/mnt/a,b"}},
		{External, DestinationSettings{Kind: KindDrive, Label: "a/b", Filesystem: "exfat"}},
		{External, DestinationSettings{Kind: KindDrive, Label: "usb", Filesystem: "ntfs"}},
		{External, DestinationSettings{Kind: KindNFS, Server: "nas", Share: "srv"}},
		{External, DestinationSettings{Kind: KindNFS, Server: "nas,rw", Share: "/srv"}},
		{External, DestinationSettings{Kind: KindSMB, Server: "nas", Share: "b", Username: "a,uid=0"}},
		{External, DestinationSettings{Kind: KindSMB, Server: "nas", Share: "", Username: "a"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "ftp://x", Bucket: "abc", AccessKeyID: "k"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://x/path", Bucket: "abc", AccessKeyID: "k"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://x", Bucket: "AB", AccessKeyID: "k"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://x", Bucket: "abc", Prefix: "a/../b", AccessKeyID: "k"}},
		{Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://x", Bucket: "abc"}},
	}
	for _, c := range bad {
		_, err := c.in.validate(c.name, folders)
		var invalidErr *InvalidDestinationError
		if !errors.As(err, &invalidErr) {
			t.Errorf("validate(%s, %+v) = %v, want an InvalidDestinationError", c.name, c.in, err)
		}
	}
	if _, err := (DestinationSettings{Kind: KindFolder, Path: "/mnt"}).validate(HubDisk, folders); !errors.Is(err, ErrNoDestination) {
		t.Errorf("the Hub's disk can be set: %v", err)
	}
}

func TestSecretsAreRequiredAndMountable(t *testing.T) {
	smb := DestinationSettings{Kind: KindSMB}
	if smb.validSecret("") == nil || smb.validSecret("a,b") == nil || smb.validSecret("good pass") != nil {
		t.Error("SMB passwords: empty and comma'd ones must be refused, others kept")
	}
	s3 := DestinationSettings{Kind: KindS3}
	if s3.validSecret("") == nil || s3.validSecret("a,b/c+d") != nil {
		t.Error("secret keys: empty must be refused, commas are fine")
	}
	if (DestinationSettings{Kind: KindFolder}).validSecret("") != nil {
		t.Error("a folder needs no secret")
	}
}

func TestVolumeOptionsMountEachKindOfExternalDestination(t *testing.T) {
	cases := []struct {
		s      DestinationSettings
		secret string
		want   map[string]string
	}{
		{DestinationSettings{Kind: KindFolder, Path: "/mnt/usb"}, "", map[string]string{"type": "none", "o": "bind", "device": "/mnt/usb"}},
		{DestinationSettings{Kind: KindDrive, Label: "My Backups", Filesystem: "ext4"}, "",
			map[string]string{"type": "ext4", "device": `/dev/disk/by-label/My\x20Backups`}},
		{DestinationSettings{Kind: KindNFS, Server: "nas", Share: "/srv/b"}, "",
			map[string]string{"type": "nfs", "o": "addr=nas,rw,nfsvers=4", "device": ":/srv/b"}},
		{DestinationSettings{Kind: KindSMB, Server: "nas", Share: "b", Username: "ana"}, "pw",
			map[string]string{"type": "cifs", "o": "addr=nas,username=ana,password=pw", "device": "//nas/b"}},
	}
	for _, c := range cases {
		if got := volumeOptions(c.s, c.secret); !maps.Equal(got, c.want) {
			t.Errorf("volumeOptions(%+v) = %v, want %v", c.s, got, c.want)
		}
	}
}

func TestBucketRepositoryReachesTheBucketWithItsKeys(t *testing.T) {
	b := &Backup{cfg: Config{Instance: "ollinone"}}
	r := b.repositoryFor(Bucket, DestinationSettings{Kind: KindS3, Endpoint: "https://s3.example", Bucket: "hub",
		Prefix: "ollinone", Region: "eu-1", AccessKeyID: "id"}, "secret")
	if r.location != "s3:https://s3.example/hub/ollinone" || r.network != bucketNetwork || r.volume != "" {
		t.Errorf("bucket repository = %+v", r)
	}
	want := []string{"AWS_ACCESS_KEY_ID=id", "AWS_SECRET_ACCESS_KEY=secret", "AWS_DEFAULT_REGION=eu-1"}
	if len(r.env) != len(want) {
		t.Fatalf("env = %v", r.env)
	}
	for i := range want {
		if r.env[i] != want[i] {
			t.Errorf("env = %v, want %v", r.env, want)
		}
	}
	ext := b.repositoryFor(External, DestinationSettings{Kind: KindFolder, Path: "/mnt/x"}, "")
	if ext.network != "none" || ext.volume != "ollinone-backup-external" || ext.location != "/repo/ollinone-backups" {
		t.Errorf("external repository = %+v", ext)
	}
}

func TestSavedSecretsOnlyGoBackWhereTheyCameFrom(t *testing.T) {
	smb := DestinationSettings{Kind: KindSMB, Server: "nas", Share: "b", Username: "ana"}
	moved, other := smb, smb
	moved.Share = "c"
	other.Server = "evil"
	if !smb.sameAccount(moved) || smb.sameAccount(other) {
		t.Error("an SMB password is kept for another share on the same server only")
	}
	s3 := DestinationSettings{Kind: KindS3, Endpoint: "https://a", Bucket: "b", AccessKeyID: "k"}
	elsewhere := s3
	elsewhere.Endpoint = "https://b"
	if !s3.sameAccount(s3) || s3.sameAccount(elsewhere) || s3.sameAccount(smb) {
		t.Error("a secret key is kept for the same endpoint, bucket and key id only")
	}
}

func TestSecretsAreKeptOutOfMessages(t *testing.T) {
	r := repository{secret: "hunter2"}
	err := r.redact(errors.New("mount failed: addr=nas,username=ana,password=hunter2"))
	if err.Error() != "mount failed: addr=nas,username=ana,password=********" {
		t.Errorf("redacted = %q", err)
	}
	if r.redact(nil) != nil {
		t.Error("nil stays nil")
	}
}
