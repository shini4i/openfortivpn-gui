# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- The profile list marks the connected profile with a shield, instead of
  showing the same icon on every profile.
- The profile editor is titled after the selected profile, and its Save and
  Forget buttons no longer compete with Connect.

### Fixed

- The status line now names the connected profile. It used to name whichever
  profile was selected, even while another one was connected.
- When the gateway certificate is not trusted, the certificate digest is now
  shown in helper mode too. Everything after the first error line used to be
  lost.
- A failed connection now shows one error dialog, instead of one for every line
  openfortivpn prints.
- Dismissing the authentication prompt on Disconnect no longer leaves the window
  stuck on "Connecting" while the tunnel comes up.
- Connecting with a passphrase-protected client key now fails with an
  explanation, instead of hanging.
- Auto-connect at startup and Connect in the tray menu no longer show an error
  when a tunnel is already up.
- Auto-reconnect now follows changes made after connecting. It uses the saved
  settings, stops when Auto Reconnect is turned off, and no longer redials a
  deleted profile.
- After the app is restarted while a tunnel is up in helper mode, the tunnel is
  shown under its profile and reconnects if it drops.
- Deleting a profile, or clicking the one already open, no longer discards
  unsaved changes.
- When a deleted profile's saved password cannot be removed from the keyring,
  the app now says so. A profile that cannot be deleted keeps its password.
- Save stays available after a save fails, so it can be tried again.
- The window no longer freezes while disconnecting.
- Disconnecting while still connecting no longer triggers an auto-reconnect when
  the tunnel comes up at the last moment.
- In a narrow window, selecting or adding a profile now opens it. The editor and
  the Connect button used to be unreachable there.
- A mistake in `config.json` no longer stops the app from starting. The file is
  kept under a new name next to it and the default settings are used.
- Profile files that cannot be read are now reported above the profile list,
  instead of only in the log.
- Session time and traffic totals no longer restart from zero when the app is
  restarted while a tunnel is up in helper mode.
- Pressing Enter in the password dialog now connects.
- Length limits on profile fields now count characters, so accented and
  non-Latin text is no longer rejected early.

## [0.5.1] - 2026-12-27

### Fixed

- Opening the application while the helper daemon already has a tunnel up now
  shows it as connected, instead of offering to connect.
- One-time passwords of up to 63 characters are now accepted, so YubiKey
  tokens work. The limit used to be 16 characters.
- Pressing Enter in the one-time password dialog now submits it.
- The one-time password is now requested after the gateway has accepted the
  password, instead of before connecting. Gateways that deliver the code by
  email or SMS could not be used, because no code is sent until the connection
  has started. Password profiles without the 2FA option also get the prompt
  instead of hanging.
- The password dialog no longer accepts a password that openfortivpn cannot
  read whole: one with a line break, or one longer than 255 bytes. Such a
  password saved earlier opens the dialog again on the next connection.
- Upgrading the package no longer stops and disables the helper daemon. A
  running helper is restarted on the new version instead, which drops an
  active tunnel. Upgrading from 0.5.0 or earlier still disables it one last
  time: re-enable it with `sudo systemctl enable --now openfortivpn-gui-helper`.

### Security

- Release binaries are now built with Go 1.27.5, which fixes excessive memory
  use when decoding JSON (GO-2026-7038).

## [0.5.0] - 2026-12-01

### Changed

- Building from source now requires Go 1.27 or newer.
- IPv6 addresses are no longer accepted as the gateway host. openfortivpn
  cannot connect to one, so such a profile always failed. Use a hostname or
  an IPv4 address instead.

### Fixed

- Pressing Disconnect while waiting to reconnect now stops reconnecting.
  The window button used to start a new connection instead. The tray item
  showed a "not connected" error and left "Reconnecting" on screen. The
  button also no longer reads "Disconnect" after reconnecting gives up.
- A new profile connected before its first Save now appears in the profile
  list. It used to be saved but stay hidden until the application restarted,
  so it could not be selected or deleted.
- Launching the application while it is already running now just shows its
  window. It used to re-run startup, which retried auto-connect on a live
  connection and cleared the connection log.
- Error messages now appear when the application runs from the tray alone.
  They were shown on the hidden window, so failures looked silent.
- When automatic reconnection stops early, for example because the saved
  password is missing, the reason is now shown.
- A disconnect that fails, such as a cancelled authentication prompt, no
  longer turns off automatic reconnection for that tunnel's next drop.
- The tray and notifications now name the profile being connected, not
  whichever profile is selected in the sidebar.
- A setting in `config.json` that the application rejects no longer stops
  every other setting from being saved. The rejected value is replaced with
  its default, and a settings change that cannot be saved is now reported.
- Without a system tray, closing the window now quits the application. It
  used to keep running with no window, no tray icon and no way to quit it.

## [0.4.2] - 2026-09-14

### Fixed

- The window and tray no longer keep reporting an active tunnel after the
  privileged helper daemon stops. Losing the helper now marks the connection
  failed and tells you what happened, instead of leaving a dead tunnel showing
  as connected until the application is restarted. A request already in flight
  when the helper stops fails immediately rather than waiting out its timeout.
- Automatic reconnection now keeps retrying up to its configured limit. Only
  the first attempt was ever made: if it failed, the sequence stopped there and
  `max_reconnect_attempts` had no effect beyond it. A reconnect that runs out
  of attempts now says so instead of leaving "Reconnecting" on screen.
- Throughput now appears after an automatic reconnect. A connection that ended
  left its address and interface name behind, and the next session measured the
  device that had gone away, so the transfer counters stayed empty for its whole
  duration.

## [0.4.1] - 2026-09-02

### Fixed

- Changing a profile's authentication method from password or 2FA to
  certificate or SAML now removes its saved password from the system keyring.
  The password used to be left behind, out of reach of the **Forget** button —
  which is hidden for those methods — and was reused if the profile was ever
  switched back to password authentication.

## [0.4.0] - 2026-08-21

### Added

- A "Saved Password" row in the profile editor's Authentication section, with a
  **Forget** button that removes the profile's password from the system keyring
  so the next connection prompts for it again. This is the only way to replace a
  stored password on a 2FA profile: openfortivpn reports a rejected one-time
  token with the same error as a rejected password, so those profiles are
  excluded from the automatic discard.

### Changed

- The username, realm and trusted-certificate fields are now checked for
  control characters and a maximum length when connecting, matching the checks
  already applied to the profile name, description and host. The limits are 256
  characters for username and realm and 128 for a trusted certificate, so
  ordinary values are unaffected.

### Fixed

- On hosts with no `resolvconf` binary, the VPN's DNS servers are now applied
  when connecting through the helper daemon. The helper's systemd sandbox
  mounted the whole filesystem read-only, so openfortivpn could not update
  `/etc/resolv.conf`: the tunnel came up but the gateway's name servers were
  silently ignored, leaving DNS queries on the host's original resolvers.
  Hosts that provide `resolvconf` — which includes anything running
  systemd-resolved — were unaffected, as openfortivpn uses that instead.
- Closed a race in the system tray's startup that could abort the application.
  Tray menu entries were created on the tray's own thread while the main window
  could already be updating them, so an update could reach an entry that did
  not exist yet. Whether it did depended on thread timing.
- Certificate-authentication profiles can now connect. Connecting demanded a
  keyring password for every method except SAML, so a certificate profile was
  held behind a prompt for a credential it has no concept of — and entering an
  arbitrary value to get past it was the only way through. Auto-reconnect no
  longer refuses these profiles for the same reason.
- Submitting the password dialog with an empty field no longer dismisses it and
  silently abandons the connection. Connect stays disabled until a password is
  entered, so the dialog can only close by connecting or being cancelled.
- A password the gateway rejects is now discarded from the keyring, so the next
  connection prompts for it again. Previously the password was stored before it
  was ever validated and reused unchecked from then on, leaving a mistyped one
  cached with no way to correct it short of deleting the profile. Profiles using
  a one-time password are excluded: a rejected token reports the same error as a
  rejected password, and acting on it would discard a working password.
- The `openfortivpn_path` setting in `config.json` now takes effect for
  connections made without the helper daemon. It was saved and validated but
  never read, so a binary installed outside the expected location could not be
  selected. If the configured path cannot be found, the binary is looked up on
  `PATH` as before. The helper daemon resolves its own binary — deliberately,
  since accepting a path over its socket would let any member of the
  `openfortivpn-gui` group choose what runs as root — so the setting is
  reported as unused when connecting through it. Point the daemon elsewhere
  with its `-openfortivpn` flag.
- The address assigned by the VPN is no longer left on screen while the
  connection is being re-established. It was only cleared on disconnect and
  failure, so the previous tunnel's address stayed visible under
  "Connecting…" and "Reconnecting…".
- Preference changes are saved as soon as they are toggled. They were only
  written when the preferences window was closed, so quitting from the tray
  with it still open discarded the change.
- The line explaining why a connection failed now reaches the connection log
  and the error dialog. openfortivpn's last output was read from a pipe that
  was closed the moment the process was reaped, so the decisive error could be
  lost and a failure could be reported as a plain disconnect. The error also
  now always arrives before the connection's final state, which is what lets a
  gateway-rejected password be discarded from the keyring.

## [0.3.6] - 2026-07-27

### Fixed

- Editing an existing profile no longer silently reverts on the next
  connection. The profile list kept a stale entry after a save, so re-selecting
  the edited profile served pre-edit data and a subsequent connect could
  overwrite the saved change with the old values. The delete confirmation
  dialog likewise showed the pre-edit name for a just-edited profile and now
  reflects the saved values.
- Entering an invalid one-time password no longer silently dismisses the 2FA
  dialog and abandons the connection. The Submit button stays disabled until a
  valid token is entered, so the dialog can no longer close without either
  submitting a valid OTP or being cancelled.
- In environments without system tray support (for example, GNOME with no
  AppIndicator extension), the main window now opens on startup instead of
  staying hidden behind a tray icon that never renders. Previously the app
  could start with no visible window and no working tray icon, leaving the UI
  unreachable. Where a tray is available, startup is unchanged — the window
  stays hidden when a profile already exists.

## [0.3.5] - 2026-06-28

### Changed

- The system tray icon is now a clean hollow shield outline that changes color
  by connection status — gray when disconnected, orange while connecting, green
  when connected — replacing the previous generic padlock. The minimal outline
  stays sharp and legible at small tray sizes, where the detailed shield artwork
  blurred into an unreadable smudge.

### Fixed

- Enforce a minimum 1-second reconnect delay so that exponential backoff and
  jitter are always applied, even when `reconnect_delay_seconds` is set to zero.
- Fix a potential invalid UTF-8 byte in structured logs when the helper daemon
  sends an unknown protocol message longer than 200 bytes.

## [0.3.4] - 2026-06-16

### Added

- Application icons (XDG hicolor set) are now installed by the deb and rpm
  packages, so the desktop entry shows a proper icon. The icon and desktop
  databases are refreshed on install.
- Release artifacts are now signed with a keyless cosign signature over the
  checksum file, and SBOMs are published alongside the packages and archives.

### Fixed

- Profile settings are now preserved when saving an existing profile.

### Security

- Hardened the privileged helper daemon. Its systemd unit now runs sandboxed
  (`NoNewPrivileges`, namespace/syscall/address-family restrictions,
  `MemoryDenyWriteExecute`, and related protections).

[Unreleased]: https://github.com/shini4i/openfortivpn-gui/compare/v0.5.1...HEAD
[0.5.1]: https://github.com/shini4i/openfortivpn-gui/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/shini4i/openfortivpn-gui/compare/v0.4.2...v0.5.0
[0.4.2]: https://github.com/shini4i/openfortivpn-gui/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/shini4i/openfortivpn-gui/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/shini4i/openfortivpn-gui/compare/v0.3.6...v0.4.0
[0.3.6]: https://github.com/shini4i/openfortivpn-gui/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/shini4i/openfortivpn-gui/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/shini4i/openfortivpn-gui/compare/v0.3.3...v0.3.4
