# Apps are forked to be natively compatible

Every App uses the one sign-in method (the Hub as an OpenID Connect provider) and the databases the Core provides, with no per-App exceptions: no separate logins and no App-owned databases. Existing open source apps are therefore forked by App Authors and changed until they comply, rather than wrapped by adapters that work around their own login and storage. This costs more work per App, and buys a Hub where every App behaves the same for sign-in, backup, Uninstall and Purge.

## Considered Options

- **Wrap upstream apps unchanged**, using whichever login they support (standard login protocol, trusted header, or their own) and letting some keep their own database. Rejected: it makes security and data handling differ App by App.
