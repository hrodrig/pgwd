package openbsd

// PledgePromises is the OpenBSD pledge(2) string applied after the metrics store
// and optional HTTP listener are opened (#80). Includes wpath/cpath/flock for
// SQLite WAL files; omits proc/exec (not needed for normal daemon operation).
// Skipped entirely when kube port-forward is enabled (see ApplyPledge call site).
const PledgePromises = "stdio rpath wpath cpath flock inet dns"
