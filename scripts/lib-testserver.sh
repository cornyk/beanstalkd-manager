# shellcheck shell=bash
# Shared helper: start throw-away test servers on a private Docker network.
#   start_test_servers <network> <name prefix> <key dir>
# Starts beanstalkd (<prefix>-bs:11300) and an SSH jump host (<prefix>-ssh:22)
# that accepts the user "jump" with the password jump-password or the key
# <key dir>/id_ed25519 (created here). The beanstalkd port is only reachable
# on the network, so tests that go "through the jump host" really do.
# Sets BS_ADDR, SSH_ADDR, SSH_USER, SSH_PASSWORD, SSH_KEY and registers an EXIT
# trap that removes the containers (including one named <prefix>-worker, if the
# caller starts it) and the network.
TEST_IMAGE=bsm-testserver:latest
# shellcheck disable=SC2034 # used by the scripts that source this file
SSH_USER=jump
# shellcheck disable=SC2034
SSH_PASSWORD=jump-password

start_test_servers() {
  local net="$1" name="$2" keydir="$3" root
  root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
  # Globals: the EXIT trap runs after this function has returned.
  _TS_NET="$net" _TS_NAME="$name"
  _ts_cleanup() {
    docker rm -f "$_TS_NAME-bs" "$_TS_NAME-ssh" "$_TS_NAME-worker" >/dev/null 2>&1 || true
    docker network rm "$_TS_NET" >/dev/null 2>&1 || true
  }
  trap _ts_cleanup EXIT
  _ts_cleanup
  if ! docker image inspect "$TEST_IMAGE" >/dev/null 2>&1; then
    docker build -q -t "$TEST_IMAGE" "$root/build/docker/test" >/dev/null
  fi
  docker network create "$net" >/dev/null

  mkdir -p "$keydir"
  rm -f "$keydir/id_ed25519" "$keydir/id_ed25519.pub"
  # As root (ssh-keygen refuses to run as a user the container does not know,
  # such as the CI runner's), then hand the files to the calling user.
  docker run --rm -v "$keydir":/k "$TEST_IMAGE" sh -c \
    "ssh-keygen -q -t ed25519 -N '' -C bsm-test -f /k/id_ed25519 && chown $(id -u):$(id -g) /k/id_ed25519 /k/id_ed25519.pub"
  docker run -d --name "$name-bs" --network "$net" "$TEST_IMAGE" beanstalkd -l 0.0.0.0 -p 11300 -z 8388608 >/dev/null
  docker run -d --name "$name-ssh" --network "$net" -v "$keydir/id_ed25519.pub":/tmp/key.pub:ro "$TEST_IMAGE" sh -c \
    'install -o jump -m 600 /tmp/key.pub /home/jump/.ssh/authorized_keys && exec /usr/sbin/sshd -D -e' >/dev/null

  echo "Waiting for the test servers..."
  if ! docker run --rm --network "$net" "$TEST_IMAGE" sh -c \
    "for i in \$(seq 30); do nc -z $name-bs 11300 && nc -z $name-ssh 22 && exit 0; sleep 1; done; exit 1"; then
    echo "test servers did not start" >&2
    docker logs "$name-ssh" 2>&1 | tail -20 >&2
    return 1
  fi
  # shellcheck disable=SC2034 # used by the scripts that source this file
  BS_ADDR="$name-bs:11300" SSH_ADDR="$name-ssh:22" SSH_KEY="$keydir/id_ed25519"
}
