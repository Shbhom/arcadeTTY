
#!/usr/bin/env python3

import errno
import fcntl
import os
import pty
import re
import select
import struct
import subprocess
import termios
import threading
import time


ACTIVE_SESSIONS = 15
ACTIVE_GAMES = 6
WAITING_SESSIONS = 30
ROUNDS = 3

MENU = "High Scores"
GAME_READY = "Press ENTER to start"
GAME_QUEUED = "Your game will launch automatically."
SESSION_REJECTED = "The waiting queue is full."

ANSI = re.compile(rb"\x1b\[[0-?]*[ -/]*[@-~]")

clients = []


class Client:
    def __init__(self, name):
        self.name = name
        self.buffer = bytearray()
        self.lock = threading.Lock()
        self.stop = threading.Event()
        self.closed = False

        self.master, slave = pty.openpty()

        try:
            fcntl.ioctl(
                slave,
                termios.TIOCSWINSZ,
                struct.pack("HHHH", 58, 160, 0, 0),
            )

            self.process = subprocess.Popen(
                [
                    "/usr/bin/ssh",
                    "-tt",
                    "-o", "HostKeyAlias=arcadetty-load-test",
                    "-o", "StrictHostKeyChecking=yes",
                    "-o", "BatchMode=yes",
                    "-o", "ControlMaster=no",
                    "-o", "ControlPath=none",
                    "-o", "ConnectTimeout=10",
                    "-p", "12224",
                    "shubhom@127.0.0.1",
                ],
                stdin=slave,
                stdout=slave,
                stderr=slave,
                env={
                    **os.environ,
                    "TERM": "xterm-256color",
                },
                start_new_session=True,
            )
        except BaseException:
            os.close(self.master)
            raise
        finally:
            os.close(slave)

        self.reader = threading.Thread(
            target=self.drain,
            daemon=True,
        )

        self.reader.start()

        clients.append(self)

    def drain(self):
        while not self.stop.is_set():
            try:
                readable, _, _ = select.select(
                    [self.master], [], [], 0.1
                )

                if not readable:
                    continue

                data = os.read(self.master, 65536)

                if not data:
                    return

            except OSError as exc:
                if exc.errno == errno.EIO:
                    return

                if self.stop.is_set():
                    return

                raise

            with self.lock:
                self.buffer.extend(data)

                if len(self.buffer) > 262144:
                    del self.buffer[:-262144]

    def output(self):
        with self.lock:
            data = bytes(self.buffer)

        return ANSI.sub(b"", data).decode(
            "utf-8",
            errors="replace",
        )

    def wait_for(self, marker, timeout=30):
        deadline = time.monotonic() + timeout

        while time.monotonic() < deadline:
            output = self.output()

            if marker.lower() in output.lower():
                return

            if self.process.poll() is not None:
                self.reader.join(timeout=0.5)

                if marker.lower() in self.output().lower():
                    return

                break

            time.sleep(0.05)

        raise RuntimeError(
            f"{self.name}: expected {marker!r}\n"
            f"Recent output:\n{self.output()[-2000:]}"
        )

    def send(self, data):
        with self.lock:
            self.buffer.clear()

        os.write(self.master, data)

    def close(self):
        if self.closed:
            return

        self.closed = True

        try:
            if self.process.poll() is None:
                self.process.terminate()

                try:
                    self.process.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    self.process.kill()
                    self.process.wait(timeout=3)
        finally:
            self.stop.set()
            self.reader.join(timeout=1)

            os.close(self.master)


def connect_active_players():
    players = []

    for i in range(ACTIVE_SESSIONS):
        client = Client(f"player-{i + 1}")
        client.wait_for(MENU)

        players.append(client)

        print(
            f"PASS: active session "
            f"{i + 1}/{ACTIVE_SESSIONS}",
            flush=True,
        )

    return players


def request_games(players):
    # The first menu item is Dino.
    for i, client in enumerate(players):
        client.send(b"\r")

        if i < ACTIVE_GAMES:
            client.wait_for(GAME_READY)
        else:
            client.wait_for(GAME_QUEUED)

    print(
        f"PASS: {ACTIVE_GAMES} games launched, "
        f"{len(players) - ACTIVE_GAMES} games queued",
        flush=True,
    )


def saturate_session_queue():
    waiting = []

    for i in range(WAITING_SESSIONS):
        client = Client(f"waiting-{i + 1}")

        client.wait_for(
            f"position #{i + 1})"
        )

        waiting.append(client)

        print(
            f"PASS: SSH queue position "
            f"{i + 1}/{WAITING_SESSIONS}",
            flush=True,
        )

    rejected = Client("overflow-client")
    rejected.wait_for(SESSION_REJECTED)

    rejected.process.wait(timeout=10)
    rejected.close()

    print(
        "PASS: excess interactive SSH session rejected",
        flush=True,
    )

    return waiting


def play_round(players, number):
    print(f"\n=== Game round {number} ===", flush=True)

    for start in range(0, len(players), ACTIVE_GAMES):
        wave = players[start:start + ACTIVE_GAMES]

        for client in wave:
            client.wait_for(GAME_READY)

        for client in wave:
            # Start the actual game.
            client.send(b"\r")

        time.sleep(3)

        for client in wave:
            # Exit the game back to the arcade.
            client.send(b"\x1b")

        for client in wave:
            client.wait_for(MENU)

        print(
            f"PASS: wave completed "
            f"({len(wave)} games)",
            flush=True,
        )

    print(
        f"PASS: round {number}, all players back in menu",
        flush=True,
    )


def drain_session_queue(players, waiting):
    # Release exactly one admitted session.
    players[0].close()

    # Each queued session should receive that slot
    # in FIFO order, then release it to the next.
    for i, client in enumerate(waiting):
        client.wait_for(MENU)

        print(
            f"PASS: FIFO SSH handoff "
            f"{i + 1}/{len(waiting)}",
            flush=True,
        )

        client.close()


def main():
    started = time.monotonic()

    try:
        print("=== Active session saturation ===")
        players = connect_active_players()

        print("\n=== Game capacity saturation ===")
        request_games(players)

        print("\n=== SSH waiting queue saturation ===")
        waiting = saturate_session_queue()

        print(
            "\nPeak-load checkpoint: holding for 10 seconds",
            flush=True,
        )

        time.sleep(10)

        play_round(players, 1)

        for number in range(2, ROUNDS + 1):
            request_games(players)
            play_round(players, number)

        print("\n=== SSH FIFO queue drainage ===")
        drain_session_queue(players, waiting)

        print("\n=== Final cleanup ===")

        for client in players:
            client.close()

        elapsed = time.monotonic() - started

        print("\nALL LOAD TEST SCENARIOS PASSED")
        print(f"Game executions: {ACTIVE_SESSIONS * ROUNDS}")
        print(f"Active session limit: {ACTIVE_SESSIONS}")
        print(f"Game concurrency limit: {ACTIVE_GAMES}")
        print(f"Waiting session limit: {WAITING_SESSIONS}")
        print(f"Elapsed: {elapsed:.2f}s")

    finally:
        for client in reversed(clients):
            client.close()


if __name__ == "__main__":
    main()

