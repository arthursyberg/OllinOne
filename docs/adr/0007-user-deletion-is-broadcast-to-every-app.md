# User Deletion is broadcast to every App

When an Admin deletes a User, the Core announces it after 24 hours and every App must erase everything of that User's, keeping only items shared with others, credited to "deleted user". This is part of the App contract because the Hub cannot see inside an App's data, and since automated checks cannot verify it, Official review checks it by hand. Backups are not rewritten: a deleted User's data ages out over the retention window, and the Hub keeps a list of deleted Users so that any restore erases them again straight away.

## Considered Options

- **Rewrite every backup to remove the User.** Rejected: slow and risky with encrypted, deduplicated backups.
- **Keep their content, credited to "deleted user".** Rejected for anything not shared with others: deleted means gone.
