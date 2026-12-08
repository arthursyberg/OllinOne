package apppackage

// CheckUpgrade checks that next, a version of an App, may follow prev, an
// earlier version of the same App. Both should already pass Check. The data
// version must never decrease, because App Data written for a newer data
// version cannot be read by an App that expects an older one.
func CheckUpgrade(prev, next *Manifest) []Problem {
	c := &checker{}
	if next.ID != prev.ID {
		c.add("id", "%q is a different App from %q", next.ID, prev.ID)
	}
	if next.DataVersion < prev.DataVersion {
		c.add("dataVersion", "%d is lower than %d in version %s; the data version must never decrease", next.DataVersion, prev.DataVersion, prev.Version)
	}
	return c.problems
}
