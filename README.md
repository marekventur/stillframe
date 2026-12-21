# Stillframe

Stillframe is an unofficial Android and self-hosted web client for existing Frameo photo frames. Send photos, browse the gallery, and manage photos with the frame owner's permission. Keep the Frameo software running on the frame and connected to the internet so Stillframe can reach it through Frameo's encrypted relay.

## Android

Install the APK from [GitHub Releases](https://github.com/i6-xx/stillframe/releases/latest). It supports Android 9 and later on ARM64 phones and x86-64 emulators.

### Pair and send

1. Tap **Add friend** on your Frameo frame. In Stillframe, tap **Pair a frame**, then enter the friend code or tap **Scan QR code**.
2. To use an invitation from the Frameo Android app, open **Connected frames**, tap the share icon beside a frame, and share the invitation with Stillframe. You can also paste the invitation or friend code into **Import from Frameo**.
3. Tap **Pair frame**. The frame name and sender name are optional. You can edit both later under **Frame settings** in the frame picker.
4. Tap **Add photos**, or share photos with Stillframe from another Android app. Review the draft, add a caption if you want, choose whether to fit the whole photo, and send it to the selected frame.

Android sends up to 30 photos at a time. It converts each image to JPEG, caps the longest edge at 2560 pixels, and strips the original file metadata. Stillframe counts a photo as sent after the frame acknowledges it. If a photo was unconfirmed, check the frame before retrying it.

### Browse and manage photos

Select a frame in the frame picker, tap **Request photo access**, and approve the request on the frame. Open a photo to preview it or tap **Download** to save the original stored on the frame. Stillframe caches previews on the device and fetches the current photo list and permissions from the frame.

Tap **Request management access** and approve it on the frame to display visible photos, hide or show photos in the slideshow, or delete them. To act on several photos, tap **Select** or press and hold a photo. Use **Download** to save the selected originals to a folder, or use **Hide**, **Show**, or **Delete**.

Android stores pairing credentials in private app storage. Clearing app data or uninstalling Stillframe removes the local pairings. The frame owner can revoke access from the frame's friend list.

## Stillframe Web

With Go 1.26 or later installed, run these commands from the repository root.

```powershell
cd transport
go run -buildvcs=false ./cmd/stillframe-web
```

Open [http://127.0.0.1:8787](http://127.0.0.1:8787) and keep the server running. Use `-port` to change the port. Web pairings are stored in `Stillframe Web/frames.json` under your user configuration directory, such as `%AppData%` on Windows. Use `-config` to select a different file.

### Send and manage photos

1. Choose **Pair a frame**. Enter the friend code from the frame's **Add friend** screen, a frame name, and a sender name.
2. Tap **Add photos** or drop images onto the page. Review up to 30 photos, add a shared caption, choose how the photos fit on the frame, and send.
3. In **Frame gallery**, request photo access and get approval on the frame. You can then preview photos and download originals. With management access, you can display visible photos or delete photos from the frame.

The browser converts photos to JPEG with a maximum long edge of 2560 pixels and sends the original EXIF capture date separately when available. HEIC photos work in every browser: one that cannot open them, such as Chrome or Firefox, converts them itself with a bundled decoder. Use **Sort by** to switch between **Photo date** and **Upload date**, and **Order** to choose the sort direction. The gallery labels missing or unverified capture dates and puts those photos last when sorting by photo date. Use **Load more photos** to continue browsing.

### LAN and Cloudflare Access

For access from another device on a trusted Wi-Fi network, start the server with `-lan-ip` set to the host computer's private IPv4 address. Set `STILLFRAME_WEB_PASSWORD` to a password of at least 20 characters, then open the host address in your browser and sign in as `stillframe`. LAN access uses HTTP. Use `-lan-no-password` only on a trusted network where everyone with access may use the app.

If you use a reverse proxy, set its upstream `Host` header to the Stillframe listener address, such as `127.0.0.1:8787`. When the site is served over HTTPS behind Cloudflare Access, the account menu shows your email and offers **Sign out** through Cloudflare Access.

## Build Android from source

Use Go 1.26 or later, JDK 17, Gradle 8.10.2, Android SDK 35, and Android NDK 28.2.13676358. Set `ANDROID_HOME` and `ANDROID_NDK_HOME`, and make sure Go's binary directory is on your `PATH`.

Run from the repository root.

```powershell
go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261117202452-47699113848a
go install golang.org/x/mobile/cmd/gobind@v0.0.0-20261117202452-47699113848a
New-Item -ItemType Directory -Force app/libs | Out-Null
Push-Location transport
go test ./...
gomobile bind -trimpath '-target=android/arm64,android/amd64' -androidapi 28 -o ../app/libs/transport.aar ./mobile
Pop-Location
gradle :app:assembleDebug
```

The APK is at `app/build/outputs/apk/debug/app-debug.apk`. You can also open the project in Android Studio after generating `app/libs/transport.aar`.

## CI and Android releases

GitHub Actions runs Go tests and builds and lints Android on pushes to `main` and on pull requests. A passing build on `main` uploads the APK used by the release workflow. The [Gitleaks workflow](.github/workflows/secret-scan.yml) scans Git history for secrets.

To publish, update `versionCode` and `versionName` in `app/build.gradle`, land the changes on `main`, and wait for CI to pass. Create a matching version tag for that commit and run **Publish Android release**. The workflow signs the tagged commit's CI-built APK using the `STILLFRAME_ANDROID_KEYSTORE` Actions secret. It checks the package, version, signing certificate, and build paths, then publishes the APK and SHA-256 checksum.

```powershell
git fetch origin main
$tag = 'vX.Y.Z' # Replace with the version being released.
git tag -a $tag origin/main -m "Stillframe $tag"
git push origin "refs/tags/$tag"
gh workflow run release-android.yml --ref main -f "tag=$tag"
```

## License and upstream code

Stillframe is licensed under [GPL-3.0-only](LICENSE). The [transport notices](transport/NOTICE), [Go dependency licenses](transport/DEPENDENCY-LICENSES), and [ZXing notices](app/src/main/assets/third-party/ZXing-NOTICE.txt) describe bundled components. Stillframe Web uses ExifReader 4.57.0 under [MPL-2.0](transport/cmd/stillframe-web/site/vendor/exif-reader.LICENSE) and the unmodified WebAssembly build of [libheif](https://github.com/strukturag/libheif) from the npm package [libheif-js](https://github.com/catdad-experiments/libheif-js) 1.23.7 under [LGPL-3.0](transport/cmd/stillframe-web/site/vendor/libheif.LICENSE).

Stillframe uses the [Unframeo protocol implementation](https://github.com/borje/unframeo/tree/149f60b5ac7702f2cbb0761185b0d49a7431bf3f). The vendored protocol code is in `transport/internal` and the Android binding is in `transport/mobile`. Compatibility can change when Frameo updates its software or relay.
