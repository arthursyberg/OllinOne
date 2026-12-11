# OllinOne

OllinOne is a self-hosted hub for an all-in-one app suite. It holds no apps of its own: it installs, secures and stores data for the apps a household chooses.

## Platform

**Core**:
The OllinOne operating system, installed from a thumbstick onto a machine that then runs only OllinOne. Hosts the **Hub** and decides what an **App** may use.
_Avoid_: OS, base image, host

**Hub**:
The web app a **Core** serves, where **Users** sign in and an **Admin** manages **Apps**. One **Hub** serves one household or small team.
_Avoid_: Dashboard, server, instance, tenant

**Release**:
A numbered version of everything a **Core** runs besides Debian: the **Hub** and the services it needs, published and signed by OllinOne. A **Core** moves to a newer **Release** by itself and goes back to the previous one if the new one fails to start.
_Avoid_: Version bundle, platform version, Core version

**Alert**:
A problem with a **Hub** that an **Admin** should know about, such as an **App** that keeps failing its health check, a nearly full disk or a failed backup. Every **Alert** sits in one list in the **Hub**, and stays there until the problem is gone; the **Hub** sends no email.
_Avoid_: Notification, warning, incident

**Home Network**:
The addresses a household's own devices use at home. First-run setup starts only from the **Home Network**, **Tunnel Repair** is only offered on it, and the **Repair Key** only works from it. A connection that comes through the **Tunnel** is never from the **Home Network**, whatever address it shows.
_Avoid_: LAN, local network, intranet

**Repair Key**:
The one SSH key that may log in to a **Core** as its superuser, from the **Home Network** only, to repair the machine by hand. An **Admin** may set it during first-run setup or later in the **Hub**'s settings, and may remove it. Without one, nobody can log in over SSH, and no password ever can.
_Avoid_: SSH key, authorized key, root key, admin key

**Tunnel**:
How every device reaches a **Hub** and every **App**, at home and away alike: at the **Admin**'s own domain, through a Cloudflare Tunnel in the **Admin**'s own Cloudflare account. Set up as the first step of first-run setup and never turned off; an **Admin** can later change its token or move the **Hub** to another domain. Without the internet the **Hub** cannot be reached. Cloudflare can see the traffic that passes through it.
_Avoid_: Remote access, port forwarding, external access, cloud access

**Tunnel Repair**:
Giving a **Hub** a new tunnel token while its **Tunnel** is down and nobody can reach it, from a page at the **Core**'s own address that appears only then, only on the home network, and only for the recovery code from the **Recovery Kit**.
_Avoid_: Recovery mode, reconnect, fallback access

## People

**User**:
A person with an account on a **Hub**. Signs in once at the **Hub** to reach every **App** they may use.
_Avoid_: Account, member

**Admin**:
A **User** who may install and remove **Apps** and reach the **Hub**'s other restricted screens. Every **Hub** has at least one.
_Avoid_: Owner, superuser

**Restriction**:
An **Admin**'s choice that only the **Users** they name may open an **App**. Every other **User** doesn't see the **App** on their home screen and is refused when signing in to it. Without one, every **User** may open every **App**. Kept with the **App Data**, so it holds again if the **App** is **Uninstalled** and installed again, and goes with a **Purge**.
_Avoid_: Permission, ACL, allow list

**User Deletion**:
An **Admin** removing a **User** from a **Hub**. After 24 hours every **App** erases everything of theirs, except items shared with others, which stay credited to "deleted user". A restored backup never brings a deleted **User** back.
_Avoid_: Account removal, offboarding

**App Author**:
Someone who builds or forks an **App** so it is fully compatible with OllinOne and publishes it to a **Source**. Not necessarily a **User** of any **Hub**.
_Avoid_: Developer, publisher, maintainer

## Apps and the Shop

**App**:
A piece of software a **Hub** runs on behalf of its **Users**, reachable only at the address the **Hub** gives it, using only the sign-in and databases the **Core** provides. Never part of the OllinOne repo itself.
_Avoid_: Plugin, service, module

**Notice**:
A signed message the **Hub** sends an **App** at the endpoint its **App Package** declares, which the **App** acknowledges once it has acted on it. The only one is **User Deletion**: the **Hub** retries until every **App** confirms, and holds the notice for an **Uninstalled** **App** until it is installed again.
_Avoid_: Webhook, event, callback

**Sister App**:
An optional phone app an **App Author** ships alongside an **App**, which a **User** connects to their **Hub** by **Pairing**.
_Avoid_: Mobile app, companion app, client

**Pairing**:
Connecting a **User**'s phone to one **App**: the **Sister App** learns the **Hub**'s address by scanning a QR code the **Hub** shows, or the **User** types it, and the **User** signs in at the **Hub** as in any browser. Every **Sister App** connects this way and no other.
_Avoid_: Linking, connecting, device login

**First-party App**:
An **App** the OllinOne team builds and maintains itself, when forking an existing app would mean changing too much. Lives in its own repo and is published to the **Official Source** like any other **App**.
_Avoid_: Native app, built-in app, core app

**Help Wiki**:
The **First-party App** that serves OllinOne's own help inside every **Hub**, written by OllinOne, and kept as small as possible so it doubles as the example for **App Authors**.
_Avoid_: Docs app, manual, example app

**App Package**:
What an **App Author** publishes so a **Hub** can install an **App**: a manifest declaring what the **App** needs from the **Core**, plus its container images.
_Avoid_: Bundle, manifest, recipe

**Shop**:
The **Hub** screen where an **Admin** browses and installs **Apps** from the **Official Source** and the **Community Source**.
_Avoid_: Store, marketplace, catalog

**Source**:
A list of **App Packages** the **Shop** draws from. There are exactly two: the **Official Source** and the **Community Source**.
_Avoid_: Repo, registry, store

**Official Source**:
The list of **Apps** that the OllinOne team has reviewed by hand, each promoted from the **Community Source** and reviewed again at every new version.
_Avoid_: Approved shop, verified store

**Community Source**:
The list of **Apps** that any **App Author** may publish to, gated by automated checks but not reviewed by OllinOne, shown in the **Shop** marked as unreviewed.
_Avoid_: Public shop, third-party store

## Data

**App Data**:
Everything an **App** has stored: its databases and its files. Owned by the **Hub**, not the **App**, so it outlives the **App**'s installation.
_Avoid_: Volumes, app storage

**Uninstall**:
Removing an **App** from a **Hub**. By default its **App Data** is kept, and installing the same **App** again picks it back up; the **Admin** may instead choose to **Purge** at the same time.
_Avoid_: Remove, delete

**Recovery Kit**:
The printed set of emergency keys an **Admin** keeps outside the **Hub**: a recovery code for regaining **Admin** access and for **Tunnel Repair**, the backup encryption key, and the disk's recovery key. Without it, backups of **App Data** cannot be restored.
_Avoid_: Backup key, recovery code, recovery sheet

**Backup Destination**:
A place a **Hub** writes its nightly backups to: its own disk always, plus at most one external drive or network share and one S3-compatible bucket the **Admin** owns. Each holds the backups on its own, encrypted with the backup key from the **Recovery Kit**, and is tested before it is saved.
_Avoid_: Repository, target, backup location

**Test Restore**:
The weekly proof that a **Backup Destination**'s backups can be read back: the **Hub** checks the destination's integrity, restores a sampled **App**'s **App Data** from its latest backup into a scratch area and checks it, without touching the **App** itself. A failed **Test Restore** is an **Alert**.
_Avoid_: Restore test, backup verification, drill

**Hub Restore**:
Bringing a whole **Hub** back from a **Backup Destination** onto a freshly installed **Core**, after the machine it ran on died: once first-run setup has set up the **Tunnel**, an **Admin** chooses it instead of creating the first **Admin**, with the backup key from the **Recovery Kit**. **Users**, settings, installed **Apps** with their **App Data**, kept **App Data** of **Uninstalled** **Apps** and secrets all come back, and every **App** erases deleted **Users** again. The restored **Hub** keeps the **Tunnel** set up on the fresh **Core**, not the backup's, so it may be on another domain: every **App** then comes back at that domain's addresses.
_Avoid_: Disaster recovery, full restore, migration

**Purge**:
Permanently destroying an **App**'s **App Data**, either while it is **Uninstalled** or later, for an **App** that was **Uninstalled** with its data kept.
_Avoid_: Wipe, delete data
