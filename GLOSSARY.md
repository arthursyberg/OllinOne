# OllinOne

OllinOne is a self-hosted hub for an all-in-one app suite. It holds no apps of its own: it installs, secures and stores data for the apps a household chooses.

## People

**Hub**:
One running install of OllinOne, serving one household or small team.
_Avoid_: Server, instance, tenant

**User**:
A person with an account on a **Hub**. Signs in once at the **Hub** to reach every **App** they may use.
_Avoid_: Account, member

**Admin**:
A **User** who may install and remove **Apps** and reach the **Hub**'s other restricted screens. Every **Hub** has at least one.
_Avoid_: Owner, superuser

## Apps and the Shop

**App**:
A piece of software a **Hub** runs on behalf of its **Users**, reachable only through the **Hub**. Never part of the OllinOne repo itself.
_Avoid_: Plugin, service, module

**Shop**:
The **Hub** screen where an **Admin** browses and installs **Apps** from the **Official Source** and the **Community Source**.
_Avoid_: Store, marketplace, catalog

**Official Source**:
The list of **Apps** that OllinOne has reviewed and approved.
_Avoid_: Approved shop, verified store

**Community Source**:
The list of **Apps** that others publish without OllinOne's review, shown in the **Shop** marked as unreviewed.
_Avoid_: Public shop, third-party store

## Data

**App Data**:
Everything an **App** has stored: its databases and its files. Owned by the **Hub**, not the **App**, so it outlives the **App**'s installation.
_Avoid_: Volumes, app storage

**Uninstall**:
Removing an **App** from a **Hub**. By default its **App Data** is kept, and installing the same **App** again picks it back up; the **Admin** may instead choose to **Purge** at the same time.
_Avoid_: Remove, delete

**Purge**:
Permanently destroying an **App**'s **App Data**, either while it is **Uninstalled** or later, for an **App** that was **Uninstalled** with its data kept.
_Avoid_: Wipe, delete data
