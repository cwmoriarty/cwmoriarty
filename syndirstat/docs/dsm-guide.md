# Synology DSM 7 Installation & User Guide

## 1. Install via Community Package Source

1. Sign in to Synology DSM (`7.0` or newer) and open **Package Center**.
2. Click **Settings** (top-right) and open the **Package Sources** tab.
3. Click **Add** and enter:
   - **Name**: `cpan.zip`
   - **Location**: `https://cpan.zip`
4. Click **OK**, select the **Community** tab in the left sidebar, and install **SynDirStat**.

---

## 2. Manual SPK Installation

For offline NAS systems or manual installation:

1. Download the appropriate `.spk` from [https://cpan.zip](https://cpan.zip):
   - **Universal (x86_64 + ARM64)**: `syn-dirstat-all-1.2.0.spk`
   - **Intel / AMD 64-bit**: `syn-dirstat-x86_64-1.2.0.spk`
   - **ARM 64-bit**: `syn-dirstat-arm64-1.2.0.spk`
2. Open DSM **Package Center** and click **Manual Install**.
3. Select the downloaded `.spk` file and complete the wizard.

---

## 3. Shared Folder Permissions on DSM 7

DSM 7 runs third-party packages as an unprivileged internal user (`syn-dirstat`). If a scan reports skipped folders under **Inaccessible folders** on the Overview tab:

1. Open **Control Panel** -> **Shared Folder**.
2. Select the shared folder and click **Edit** -> **Permissions**.
3. Change the dropdown from *Local users* to **System internal user**.
4. Check **Read only** next to `syn-dirstat` and click **Save**.

---

## 4. Security & LAN Access

- **Read-Only Scanning**: SynDirStat never modifies, moves, or deletes files on your volumes.
- **Access Password**: SynDirStat listens on port `8742`. To restrict access on shared networks, open **Settings** -> **Access** inside SynDirStat and set an access password.
- **No External Requests**: All scans, treemaps, and SQLite snapshots stay locally on your NAS.
