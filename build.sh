#!/usr/bin/env bash
# scopuseye - Guido Cauli
# Compila i binari per tutte le piattaforme in ./dist e li impacchetta.
#
#   ./build.sh                      tutto: CLI + GUI, archivi .tar.gz/.zip
#   ./build.sh --formats tar,zip,deb,rpm,arch,bin
#   ./build.sh --targets linux/amd64,windows/amd64 --no-gui
#   ./build.sh --clean
#
# CLI (senza CGO): compilata per tutte le piattaforme da qualunque sistema.
# GUI (Fyne, CGO): serve un compilatore C per la piattaforma di destinazione:
#   linux/amd64    gcc + libgl1-mesa-dev xorg-dev (Debian/Ubuntu)
#   linux/arm64    aarch64-linux-gnu-gcc + le stesse librerie per arm64 (multiarch)
#   windows/amd64  x86_64-w64-mingw32-gcc (pacchetto gcc-mingw-w64-x86-64 / mingw-w64-gcc)
#   darwin/*       solo da macOS (Xcode command line tools) o con osxcross (o64-clang/oa64-clang)
# Le piattaforme GUI senza compilatore vengono saltate e segnalate nel riepilogo.
# La GLFW di Fyne collega anche Wayland: per la GUI servono anche
# libwayland-dev e libxkbcommon-dev (per l'architettura di destinazione).
#
# Formati: tar (.tar.gz per Linux e FreeBSD), zip (.zip per Windows e macOS),
# bin (cartelle con gli eseguibili), deb, rpm, arch (pacchetti Linux, con nfpm,
# installato se manca). In dist/ anche SHA256SUMS.
set -uo pipefail

cd "$(dirname "$0")"
ROOT=$(pwd)
DIST="$ROOT/dist"
VERSION=$(sed -n 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"\(.*\)"/\1/p' internal/version/version.go)
CLI_TARGETS="linux/amd64 linux/arm64 linux/arm windows/amd64 windows/arm64 darwin/amd64 darwin/arm64 freebsd/amd64"
GUI_TARGETS="linux/amd64 linux/arm64 windows/amd64 darwin/amd64 darwin/arm64"
FORMATS="tar,zip"
WANT_TARGETS=""
DO_CLI=1
DO_GUI=1

usage() { sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

while [ $# -gt 0 ]; do
  case "$1" in
    -f|--formats) FORMATS="$2"; shift 2 ;;
    -t|--targets) WANT_TARGETS="${2//,/ }"; shift 2 ;;
    --no-gui) DO_GUI=0; shift ;;
    --gui-only) DO_CLI=0; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --clean) rm -rf "$DIST"; echo "rimossa $DIST"; exit 0 ;;
    -h|--help) usage 0 ;;
    *) echo "opzione sconosciuta: $1" >&2; usage 2 ;;
  esac
done
for f in ${FORMATS//,/ }; do
  case "$f" in tar|zip|bin|deb|rpm|arch) ;; *) echo "formato sconosciuto: $f (tar|zip|bin|deb|rpm|arch)" >&2; exit 2 ;; esac
done
has_fmt() { case ",$FORMATS," in *",$1,"*) return 0 ;; esac; return 1; }
wanted() { [ -z "$WANT_TARGETS" ] && return 0; for t in $WANT_TARGETS; do [ "$t" = "$1" ] && return 0; done; return 1; }

command -v go >/dev/null || { echo "serve Go (https://go.dev/dl/)" >&2; exit 1; }
echo "scopuseye $VERSION -> $DIST (formati: $FORMATS)"
mkdir -p "$DIST"
STAGE="$DIST/_stage"   # non nascosta: nfpm ignora le cartelle che iniziano con "."
rm -rf "$STAGE"; mkdir -p "$STAGE"

declare -a OK=() SKIP=() FAIL=()
LDFLAGS="-s -w"

exe() { [ "$1" = windows ] && echo ".exe"; }

# lasterr: la riga d'errore più utile di un log (non il comando del linker)
lasterr() {
  local l
  l=$(grep -E "cannot find|undefined reference|error:|ERROR|Error|failed|fatal" "$1" | grep -v -- "-Wl," | sed 's/^[[:space:]]*//' | grep -v '^ERROR$' | tail -1)
  [ -z "$l" ] && l=$(grep -v '^[[:space:]]*$' "$1" | grep -v -- "-Wl," | tail -1)
  echo "${l:0:220}"
}

build_cli() { # os arch
  local os=$1 arch=$2 out="$STAGE/$1-$2"
  mkdir -p "$out"
  local goarm=""; [ "$arch" = arm ] && goarm=7
  if CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=$goarm go build -trimpath -ldflags "$LDFLAGS" \
       -o "$out/scopuseye$(exe "$os")" ./cmd/scopuseye 2>"$STAGE/err.log"; then
    OK+=("cli $os/$arch")
  else
    FAIL+=("cli $os/$arch: $(lasterr "$STAGE/err.log")"); rm -rf "$out"
  fi
}

gui_cc() { # os arch -> compilatore C oppure vuoto
  local host_os host_arch
  host_os=$(go env GOHOSTOS); host_arch=$(go env GOHOSTARCH)
  case "$1/$2" in
    linux/amd64)   [ "$host_os/$host_arch" = linux/amd64 ] && command -v gcc ;;
    linux/arm64)   if [ "$host_os/$host_arch" = linux/arm64 ]; then command -v gcc; else command -v aarch64-linux-gnu-gcc; fi ;;
    windows/amd64) command -v x86_64-w64-mingw32-gcc ;;
    darwin/amd64)  if [ "$host_os" = darwin ]; then echo "clang -arch x86_64"; else command -v o64-clang; fi ;;
    darwin/arm64)  if [ "$host_os" = darwin ]; then echo "clang -arch arm64"; else command -v oa64-clang; fi ;;
  esac
}

build_gui() { # os arch
  local os=$1 arch=$2 out="$STAGE/$1-$2" cc
  cc=$(gui_cc "$os" "$arch") || true
  if [ -z "$cc" ]; then
    SKIP+=("gui $os/$arch: manca il compilatore C per la piattaforma"); return
  fi
  mkdir -p "$out"
  local ld="$LDFLAGS" pkg=""
  [ "$os" = windows ] && ld="$ld -H=windowsgui"
  [ "$os/$arch" = linux/arm64 ] && [ "$(go env GOHOSTARCH)" != arm64 ] && pkg="/usr/lib/aarch64-linux-gnu/pkgconfig"
  if (cd gui && CGO_ENABLED=1 CC="$cc" PKG_CONFIG_PATH="$pkg" GOOS=$os GOARCH=$arch \
        go build -trimpath -ldflags "$ld" -o "$out/scopuseye-gui$(exe "$os")" ./cmd/scopuseye-gui) 2>"$STAGE/err.log"; then
    OK+=("gui $os/$arch")
  else
    FAIL+=("gui $os/$arch: $(lasterr "$STAGE/err.log")"); return
  fi
  if [ "$os" = linux ]; then # variante Wayland nativa
    if (cd gui && CGO_ENABLED=1 CC="$cc" PKG_CONFIG_PATH="$pkg" GOOS=$os GOARCH=$arch \
          go build -tags wayland -trimpath -ldflags "$ld" -o "$out/scopuseye-gui-wayland" ./cmd/scopuseye-gui) 2>"$STAGE/err.log"; then
      OK+=("gui-wayland $os/$arch")
    else
      SKIP+=("gui-wayland $os/$arch: librerie Wayland mancanti (libwayland-dev libxkbcommon-dev per $arch)")
    fi
  fi
}

[ $DO_CLI = 1 ] && for t in $CLI_TARGETS; do wanted "$t" && build_cli "${t%/*}" "${t#*/}"; done
[ $DO_GUI = 1 ] && for t in $GUI_TARGETS; do wanted "$t" && build_gui "${t%/*}" "${t#*/}"; done

# ---- pacchetti ----
DESKTOP='[Desktop Entry]
Type=Application
Name=scopuseye
Comment=Estrazioni bibliografiche da Scopus
Exec=scopuseye-gui
Icon=system-search
Terminal=false
Categories=Office;Education;Science;'

nfpm_bin() {
  if command -v nfpm >/dev/null; then echo nfpm; return; fi
  [ -x "$(go env GOPATH)/bin/nfpm" ] && { echo "$(go env GOPATH)/bin/nfpm"; return; }
  echo "installo nfpm (pacchetti deb/rpm/arch)…" >&2
  GOBIN="$(go env GOPATH)/bin" go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest >&2 && echo "$(go env GOPATH)/bin/nfpm"
}

pkg_linux() { # dir arch
  local dir=$1 arch=$2 nf cfg
  nf=$(nfpm_bin) || { FAIL+=("pacchetti linux/$arch: nfpm non disponibile"); return; }
  local ver=${VERSION//-/\~}   # 0.5.0-dev -> 0.5.0~dev (ordinamento corretto)
  cfg="$STAGE/nfpm-$arch.yaml"
  {
    echo "name: scopuseye"
    echo "arch: $arch"
    echo "version: \"$ver\""
    echo "version_schema: none"
    echo "maintainer: \"Guido Cauli\""
    echo "description: \"Client per le API Scopus ed Elsevier: estrazioni massive riprendibili, abstract, riferimenti, full text\""
    echo "homepage: https://github.com/guidocauli/scopuseye"
    echo "license: \"Proprietary\""
    echo "contents:"
    echo "  - src: $dir/scopuseye"
    echo "    dst: /usr/bin/scopuseye"
    echo "    file_info: { mode: 0755 }"
    for g in scopuseye-gui scopuseye-gui-wayland; do
      [ -f "$dir/$g" ] && { echo "  - src: $dir/$g"; echo "    dst: /usr/bin/$g"; echo "    file_info: { mode: 0755 }"; }
    done
    if [ -f "$dir/scopuseye-gui" ]; then
      echo "  - src: $dir/scopuseye.desktop"
      echo "    dst: /usr/share/applications/scopuseye.desktop"
    fi
    for doc in README.md MANUALE.md scopuseye-manuale.pdf; do
      [ -f "$dir/$doc" ] && { echo "  - src: $dir/$doc"; echo "    dst: /usr/share/doc/scopuseye/$doc"; }
    done
    if [ -f "$dir/scopuseye-gui" ]; then # librerie grafiche della GUI (la CLI non ne ha bisogno)
      echo "overrides:"
      echo "  deb:"
      echo "    depends: [libgl1, libx11-6, libxcursor1, libxrandr2, libxinerama1, libxi6, libxxf86vm1, libwayland-client0, libwayland-cursor0, libwayland-egl1, libxkbcommon0]"
      echo "  rpm:"
      echo "    depends: [libglvnd-glx, libX11, libXcursor, libXrandr, libXinerama, libXi, libXxf86vm, libwayland-client, libwayland-cursor, libwayland-egl, libxkbcommon]"
      echo "  archlinux:"
      echo "    depends: [libglvnd, libx11, libxcursor, libxrandr, libxinerama, libxi, libxxf86vm, wayland, libxkbcommon]"
    fi
  } > "$cfg"
  for f in deb rpm arch; do
    has_fmt "$f" || continue
    local packager=$f; [ "$f" = arch ] && packager=archlinux
    if "$nf" package --config "$cfg" --packager "$packager" --target "$DIST/" >"$STAGE/err.log" 2>&1; then
      OK+=("pacchetto $f linux/$arch")
    else
      FAIL+=("pacchetto $f linux/$arch: $(lasterr "$STAGE/err.log")")
    fi
  done
}

for d in "$STAGE"/*-*; do
  [ -d "$d" ] || continue
  plat=$(basename "$d"); os=${plat%-*}; arch=${plat#*-}
  cp README.md "$d/"
  for doc in docs/MANUALE.md docs/scopuseye-manuale.pdf; do # manuale, se presente
    [ -f "$doc" ] && cp "$doc" "$d/"
  done
  [ -f "$d/scopuseye-gui" ] && printf '%s\n' "$DESKTOP" > "$d/scopuseye.desktop"
  name="scopuseye-$VERSION-$os-$arch"
  if has_fmt bin; then
    mkdir -p "$DIST/bin/$name"; cp -a "$d"/. "$DIST/bin/$name/"
  fi
  rm -rf "$STAGE/$name"; cp -a "$d" "$STAGE/$name"
  if has_fmt tar && [ "$os" != windows ] && [ "$os" != darwin ]; then
    tar -C "$STAGE" -czf "$DIST/$name.tar.gz" "$name" && OK+=("archivio $name.tar.gz")
  fi
  if has_fmt zip && { [ "$os" = windows ] || [ "$os" = darwin ]; }; then
    if command -v zip >/dev/null; then
      (cd "$STAGE" && rm -f "$DIST/$name.zip" && zip -qr "$DIST/$name.zip" "$name") && OK+=("archivio $name.zip")
    else
      FAIL+=("archivio $name.zip: comando zip mancante")
    fi
  fi
  if [ "$os" = linux ] && { has_fmt deb || has_fmt rpm || has_fmt arch; }; then
    nfarch=$arch; [ "$arch" = arm ] && nfarch=arm7
    pkg_linux "$d" "$nfarch"
  fi
done
[ -n "${KEEP_STAGE:-}" ] || rm -rf "$STAGE"

# checksum di tutto ciò che è stato prodotto
(cd "$DIST" && find . -maxdepth 1 -type f ! -name SHA256SUMS -printf '%f\n' | sort | xargs -r sha256sum > SHA256SUMS)

echo
echo "== riepilogo =="
for x in "${OK[@]}"; do echo "  ok       $x"; done
for x in "${SKIP[@]}"; do echo "  saltato  $x"; done
for x in "${FAIL[@]}"; do echo "  ERRORE   $x"; done
echo "contenuto di $DIST:"; ls -1 "$DIST" | sed 's/^/  /'
[ ${#FAIL[@]} -eq 0 ]
