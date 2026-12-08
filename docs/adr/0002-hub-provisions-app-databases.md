# The Hub provisions every App's databases

The Hub runs shared database servers for the engines OllinOne supports, and each App declares what it needs and receives its own database and credentials from the Hub, alongside Hub-owned file storage. This is what lets backup, Uninstall-without-loss and Purge work the same way for every App.

## Considered Options

- **App ships its own database container, Hub owns only the storage beneath it.** Dropped: an App that needs an engine OllinOne does not offer is not installable until OllinOne supports that engine. No App brings its own database.
