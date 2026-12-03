# Shared by the fake CLIs. HOME is a temp folder owned by the test:
#   $HOME/mode/<tool>  holds the behaviour (ok, notsignedin, expired, exit-early, never-ready, die-once, fail-restarts)
#   $HOME/calls.log    gets one line per call
HERE=$(cd "$(dirname "$0")" && pwd)
record() { echo "$*" >> "$HOME/calls.log"; }
mode() { cat "$HOME/mode/$1" 2>/dev/null || echo ok; }
# serve TOOL PORT READY_LINE: behave like a tunnel helper that listens on PORT.
serve() {
  sleep 300 & echo $! > "$HOME/child.pid"   # a grandchild, to prove the whole process group is ended
  case "$(mode "$1")" in
    exit-early) echo "$1: cannot listen: bind: address already in use" >&2; exit 1;;
    never-ready) sleep 30; exit 0;;
    die-once)
      n=$(cat "$HOME/starts" 2>/dev/null || echo 0); echo $((n + 1)) > "$HOME/starts"
      if [ "$n" = 0 ]; then python3 "$HERE/../listen.py" "$2" "$3" 0.4; exit 1; fi;;
    fail-restarts) # the first start works for a moment, every later one fails
      n=$(cat "$HOME/starts" 2>/dev/null || echo 0); echo $((n + 1)) > "$HOME/starts"
      if [ "$n" = 0 ]; then python3 "$HERE/../listen.py" "$2" "$3" 0.3; exit 1; fi
      echo "$1: cannot listen: bind: address already in use" >&2; exit 1;;
  esac
  exec python3 "$HERE/../listen.py" "$2" "$3"
}
