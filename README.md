# USB Gamepad Monitor

Ubuntu と macOS のターミナルで USB ゲームパッドのボタン、十字キー、アナログ入力を確認するツールです。

- **Ubuntu** では、DirectInput 向け USB HID モードと `xpad` などが認識する XInput 向け Xbox 互換モードを evdev で読み取ります。 [Linux Gamepad Specification](https://docs.kernel.org/input/gamepad.html) · [xpad ドライバー](https://docs.kernel.org/input/devices/xpad.html)
- **macOS** では、D-Input 有線接続など、標準の USB HID ゲームパッドとジョイスティックを IOKit で読み取ります。追加ドライバーは不要です。 [Apple の IOKit HID API](https://developer.apple.com/documentation/iokit/iohidmanager_h)

Windows 側の DirectInput / XInput の認識やマッピングを検証する場合は Windows での確認が必要です。

## ビルドと起動

ビルド済みバイナリは [GitHub Releases](https://github.com/74th/usbgamepad-monitor/releases) から取得できます。
OS と CPU に合ったアーカイブを展開し、`./usbgamepad-monitor --version` でバージョンを確認できます。

Go 1.23 以上でビルドできます。対応アーキテクチャは amd64 と arm64 です。実行にはビルド済みのバイナリひとつを使います。

```sh
CGO_ENABLED=0 go build -o bin/usbgamepad-monitor .
./bin/usbgamepad-monitor
```

最初に検出した USB ゲームパッドを表示します。接続待ちや再接続にも対応します。`--list` で候補を確認できます。

### 8BitDo Pro 3 を Mac で試す

メーカーの案内に沿って D-Input モードに切り替え、USB ケーブルで Mac に接続します。Pro 3 のメーカー対応表では macOS 26 が要件です。 [8BitDo の Apple 対応表](https://www.8bitdo.com/apple/)

```sh
./bin/usbgamepad-monitor --list
./bin/usbgamepad-monitor
```

複数台接続している場合は、`--list` の左端に出る `hid:...` を引数に指定できます。この ID は抜き差しで変わることがあるので、再接続も監視する場合は引数を省略してください。

Linux から Mac 用にビルドする場合は、Apple Silicon には `GOARCH=arm64`、Intel Mac には `GOARCH=amd64` を指定します。

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o bin/usbgamepad-monitor-darwin-arm64 .
```

### Ubuntu でデバイスを指定する

複数台接続している場合や、自動検出に出ない開発中のデバイスは、対象の evdev ノードを直接指定できます。再接続でノード番号が変わる場合は、利用できる環境で `/dev/input/by-id/*-event-joystick` の該当リンクを指定してください。

```sh
./bin/usbgamepad-monitor --list
./bin/usbgamepad-monitor /dev/input/eventN
```

## 画面の見方

- 上のボタン表では、ボタン名の先頭に表示順の ID を付けます。Linux では `01:BTN_SOUTH`、macOS では `01:BTN_1` のように表示します。`DOWN` が押下中、`up` が解放状態で、`Presses` は押下回数です。画面更新より短い入力も確認できます。最上部に直近の押下を表示します。十字キーがハットとして報告される場合は方向ごとの行を表示します。
- 下の軸表では、軸表の先頭から ID を振り、スティックやアナログトリガーの現在値と範囲を表示します。`Code` 列には、Linux では evdev の入力コード、macOS では USB HID の Usage ID を表示します。
- 両方の表が画面に収まらない場合は `j` / `k` でスクロールできます。`q` または `Ctrl+C` で終了します。押下回数は接続し直すとリセットされます。

## Ubuntu で入力デバイスを開けない場合

対象の `/dev/input/eventN` に現在のユーザーの読み取り権限が必要です。権限が付与されていない環境では、ゲームパッドのノードを確認したうえで、そのノードだけに一時的に読み取り権限を付けられます。再接続でノードが作り直された場合は再設定が必要です。

```sh
sudo setfacl -m "u:$USER:r" /dev/input/eventN
```

`setfacl` は Ubuntu の `acl` パッケージに含まれます。Xbox 互換モードで evdev ノードが作られない場合は、`lsusb` やカーネルログを確認し、そのモードの USB インターフェースに `xpad` などの対応ドライバーが割り当てられているか調べてください。

## リリース

`1.0.0` のような数字のタグを GitHub にプッシュすると、GitHub Actions がタグの値をバージョンに設定し、Linux・macOS の amd64・arm64 用アーカイブを GitHub Release に添付します。
