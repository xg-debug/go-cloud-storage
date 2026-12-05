package domain

import "testing"

func TestChunkPointIDIsStableAndVersioned(t *testing.T) {
	one, err := ChunkPointID("file-1", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	two, _ := ChunkPointID("file-1", 1, 0)
	newVersion, _ := ChunkPointID("file-1", 2, 0)
	newChunk, _ := ChunkPointID("file-1", 1, 1)
	if one != two {
		t.Fatal("same chunk produced different point IDs")
	}
	if one == newVersion || one == newChunk {
		t.Fatal("version or chunk index did not change point ID")
	}
}

func TestChunkPointIDRejectsInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		fileID  string
		version int64
		index   int
	}{{"", 1, 0}, {"file", 0, 0}, {"file", 1, -1}} {
		if _, err := ChunkPointID(tc.fileID, tc.version, tc.index); err == nil {
			t.Fatalf("accepted invalid identity: %+v", tc)
		}
	}
}
