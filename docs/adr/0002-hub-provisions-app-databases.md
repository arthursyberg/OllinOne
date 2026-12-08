# The Hub provisions every App's databases

The Hub runs shared database servers for the engines OllinOne supports, and each App declares what it needs and receives its own database and credentials from the Hub, alongside Hub-owned file storage. This is what lets backup, Uninstall-without-loss and Purge work the same way for every App. An App may ship its own database container only when it needs an engine OllinOne does not offer, and then the Hub still owns the storage beneath it.
