# 382: AllocSubIDs does not list every block

2026-12-07

`blockStarts` returned one int per block, so a subuid line like
`alice:0:9223372036854775807` with block size 1 made `AllocSubIDs`
allocate `Count/size` entries. The file is root-owned and real ones hold
32-bit ids, so this was hardening (found by the ParseSubIDs fuzz, #378).

`blocks` is now an `iter.Seq` and `AllocSubIDs` pulls block i of the uid
ranges and block i of the gid ranges together until one is free. The
order and the pairing are as before, so the same ranges give the same
block and lock file names. `blockCount` counts blocks without listing
them, saturating at MaxInt, for the "all N blocks in use" error. A range
that is shorter than one block, starts below 0 or whose end overflows
int has no blocks. `ParseSubIDs` already rejects the last two.

One lock file is created per block tried, as before. With a huge range
the first free block is found at once; the loop only gets long when
that many holders are live, which cannot happen.

No wire or file format change.
