#!/bin/bash
# Offline map tiles for the phone: OpenStreetMap data for one area, cut into
# vector tiles on this laptop with Planetiler (OpenMapTiles schema), and
# served on the phone where cargadgetd's maps app looks for OSM Scout Server
# (127.0.0.1:8553, tools/auto/scout-tiles.py). The tiles are the start of
# d4rkside-maps too.
#
#   tools/auto/maps.sh build AREA   download AREA's OpenStreetMap extract from
#                                   Geofabrik (e.g. ohio, us/new-york, germany)
#                                   and build ~/maps/AREA.mbtiles. Needs Java 21+;
#                                   a US state takes minutes and a few GB of RAM
#   tools/auto/maps.sh push AREA    copy it to the phone, with the tile server as
#                                   a user service on 127.0.0.1:8553, and start it
#   tools/auto/maps.sh status       is the server up on the phone, which file
#   tools/auto/maps.sh route-build AREA
#                                   the road graph for routing, from the same
#                                   extract `build` downloaded: GraphHopper
#                                   (Apache-2.0), on this laptop, minutes and
#                                   a few GB of RAM (ROUTE_RAM, default 6g)
#   tools/auto/maps.sh route-push AREA
#                                   copy the graph and GraphHopper to the phone;
#                                   d4rkside-mapsd starts it on the first route
#
# Map data: (c) OpenStreetMap contributors, ODbL.
set -euo pipefail
cd "$(dirname "$0")"
MAPS=${MAPS:-$HOME/maps}
JAR=$MAPS/planetiler.jar
GH_VERSION=11.1
GH_JAR=$MAPS/graphhopper-web-$GH_VERSION.jar
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

host() {
  if [[ -z ${HOST:-} ]]; then
    printf 'Reach the phone over:\n  1) USB    172.16.42.1\n  2) Wi-Fi  cheetah\n'
    read -r -p 'choice [1]: ' pick
    case ${pick:-1} in 1) HOST=172.16.42.1 ;; 2) HOST=${WIFI_HOST:-cheetah} ;; *) die "1 or 2" ;; esac
  fi
  R=root@$HOST
}
AS_USER='u=$(id -nu 1000); H=$(getent passwd 1000 | cut -d: -f6)
as_user() { runuser -u "$u" -- env HOME="$H" XDG_RUNTIME_DIR=/run/user/1000 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus "$@"; }'

find_java() {
  JAVA=""; best=0
  for j in "$(command -v java 2>/dev/null)" /usr/lib/jvm/*/bin/java; do
    [[ -x $j ]] || continue
    jv=$("$j" -version 2>&1 || true)
    [[ $jv =~ version\ \"([0-9]+) ]] || continue
    (( BASH_REMATCH[1] > best )) && { best=${BASH_REMATCH[1]}; JAVA=$j; }
  done
  (( best >= 21 )) || die "$1 needs Java 21 or later; found ${best:-none} (on PATH: $(command -v java || echo none))"
  echo "Java $best: $JAVA"
}

# GraphHopper's settings: cars only, the graph read from disk on the phone,
# loopback only, and no request log (a route request is where you are going).
gh_config() {
  cat <<'YML'
graphhopper:
  datareader.file: ""
  graph.location: graph-cache
  profiles:
    - name: car
      custom_model_files: [car.json]
  profiles_ch:
    - profile: car
  profiles_lm: []
  graph.encoded_values: car_access, car_average_speed, road_access, road_class, max_speed
  prepare.min_network_size: 200
  prepare.subnetworks.threads: 1
  routing.snap_preventions_default: tunnel, bridge, ferry
  import.osm.ignored_highways: footway,construction,cycleway,path,steps,pedestrian,bridleway
  graph.dataaccess.default_type: MMAP
server:
  application_connectors:
  - type: http
    port: 8989
    bind_host: localhost
  request_log:
    appenders: []
  admin_connectors:
  - type: http
    port: 8990
    bind_host: localhost
logging:
  level: WARN
  appenders:
    - type: console
YML
}

case ${1:-} in
build)
  area=${2:-}; [[ $area =~ ^[a-z0-9/_-]+$ ]] || die "usage: tools/auto/maps.sh build AREA (a Geofabrik name: ohio, us/new-york, germany)"
  # The newest Java there is: `java` on PATH, or any JVM under /usr/lib/jvm
  # (on Arch the PATH one is whichever archlinux-java made the default, which
  # can be an older one, or none).
  find_java Planetiler
  mkdir -p "$MAPS"
  [[ -s $JAR ]] || curl -fL --progress-bar -o "$JAR" https://github.com/onthegomap/planetiler/releases/latest/download/planetiler.jar
  name=${area//\//-}
  ( cd "$MAPS" && "$JAVA" -Xmx${PLANETILER_RAM:-4g} -jar "$JAR" --download --area="$area" \
      --output="$MAPS/$name.mbtiles" --force )
  ls -la "$MAPS/$name.mbtiles" ;;
push)
  area=${2:-}; name=${area//\//-}
  [[ -s $MAPS/$name.mbtiles ]] || die "no $MAPS/$name.mbtiles: tools/auto/maps.sh build $area"
  host
  dest=$(ssh "$R" "$AS_USER"'; echo "$H/.local/share/d4rkside-maps"')
  ssh "$R" "$AS_USER"'; as_user mkdir -p "$H/.local/share/d4rkside-maps" "$H/.local/bin" "$H/.config/systemd/user"'
  echo "copying $(du -h "$MAPS/$name.mbtiles" | cut -f1) to the phone"
  scp -q "$MAPS/$name.mbtiles" "$R:$dest/$name.mbtiles"
  scp -q scout-tiles.py "$R:/tmp/d4-scout-tiles.py"
  ssh "$R" "$AS_USER"'; set -e
install -o "$u" -m 755 /tmp/d4-scout-tiles.py "$H/.local/bin/d4rkside-scout-tiles"; rm -f /tmp/d4-scout-tiles.py
chown "$u:" "'"$dest/$name.mbtiles"'"
as_user ln -sfn "'"$name.mbtiles"'" "$H/.local/share/d4rkside-maps/current.mbtiles"
as_user tee "$H/.config/systemd/user/d4rkside-scout-tiles.service" >/dev/null <<UNIT
[Unit]
Description=Offline map tiles on 127.0.0.1:8553 (for cargadgetd maps)

[Service]
ExecStart=%h/.local/bin/d4rkside-scout-tiles %h/.local/share/d4rkside-maps/current.mbtiles 8553
Restart=on-failure

[Install]
WantedBy=default.target
UNIT
as_user systemctl --user daemon-reload
as_user systemctl --user enable --now d4rkside-scout-tiles.service
as_user systemctl --user restart d4rkside-scout-tiles.service
sleep 1; as_user systemctl --user --no-pager status d4rkside-scout-tiles.service | head -5
# A new map is a new search index; the maps service rebuilds it on its next start.
as_user systemctl --user try-restart d4rkside-maps.service 2>/dev/null || true' ;;
route-build)
  area=${2:-}; name=${area//\//-}
  [[ $area =~ ^[a-z0-9/_-]+$ ]] || die "usage: tools/auto/maps.sh route-build AREA (as for build)"
  pbf=$MAPS/data/sources/${area##*/}.osm.pbf
  [[ -s $pbf ]] || pbf=$(ls "$MAPS"/data/sources/*"${area##*/}"*.osm.pbf 2>/dev/null | head -1)
  [[ -s ${pbf:-} ]] || die "no OpenStreetMap extract for $area under $MAPS/data/sources: tools/auto/maps.sh build $area first"
  find_java GraphHopper
  [[ -s $GH_JAR ]] || curl -fL --progress-bar -o "$GH_JAR" \
    "https://repo1.maven.org/maven2/com/graphhopper/graphhopper-web/$GH_VERSION/graphhopper-web-$GH_VERSION.jar"
  out=$MAPS/$name-route
  rm -rf "$out"; mkdir -p "$out"
  gh_config > "$out/config.yml"
  cp "$GH_JAR" "$out/graphhopper-web.jar"
  ( cd "$out" && "$JAVA" -Xmx${ROUTE_RAM:-6g} -Ddw.graphhopper.datareader.file="$pbf" \
      -Ddw.graphhopper.graph.dataaccess.default_type=RAM_STORE -jar graphhopper-web.jar import config.yml )
  du -sh "$out/graph-cache" ;;
route-push)
  area=${2:-}; name=${area//\//-}; out=$MAPS/$name-route
  [[ -d $out/graph-cache ]] || die "no $out/graph-cache: tools/auto/maps.sh route-build $area"
  host
  ssh "$R" 'pacman -S --needed --noconfirm jre-openjdk-headless >/dev/null && java -version 2>&1 | head -1'
  echo "copying $(du -sh "$out" | cut -f1) to the phone"
  tar -C "$out" -cf - config.yml graphhopper-web.jar graph-cache | ssh "$R" "$AS_USER"'; d="$H/.local/share/d4rkside-maps/route"
as_user systemctl --user stop d4rkside-route.service 2>/dev/null || true
as_user rm -rf "$d.new"; as_user mkdir -p "$d.new"; as_user tar -C "$d.new" -xf -
as_user rm -rf "$d"; as_user mv "$d.new" "$d"
du -sh "$d"'
  echo "the router starts with the first route (d4rkside-mapsd), or now: ./device/cheetah/58-auto.sh status" ;;
status)
  host
  ssh "$R" "$AS_USER"'; as_user systemctl --user --no-pager status d4rkside-scout-tiles.service | head -5; ls -la "$H/.local/share/d4rkside-maps/"' ;;
*) sed -n '2,26p' "$0"; exit 2 ;;
esac
