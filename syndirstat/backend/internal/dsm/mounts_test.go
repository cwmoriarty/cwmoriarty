package dsm

import (
	"strings"
	"testing"
)

func TestParseMountPoints(t *testing.T) {
	data := `/dev/md0 / ext4 rw,relatime 0 0
/dev/mapper/cachedev_0 /volume1 btrfs rw,relatime,space_cache=v2,compress=zstd 0 0
/dev/sdq1 /volumeUSB1/usbshare vfat rw 0 0
//nas/share /mnt/with\040space cifs rw 0 0
`
	m := ParseMountPoints(strings.NewReader(data))
	for _, want := range []string{"/", "/volume1", "/volumeUSB1/usbshare", "/mnt/with space"} {
		if _, ok := m[want]; !ok {
			t.Errorf("missing mount point %q in %v", want, m)
		}
	}
	// Btrfs subvolumes (shared folders) are not mount points and must not be treated as boundaries.
	if _, ok := m["/volume1/photo"]; ok {
		t.Errorf("subvolume path must not be a mount point")
	}
}
