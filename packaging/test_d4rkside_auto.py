import importlib.machinery, importlib.util, json, os, tempfile, unittest
here = os.path.dirname(os.path.abspath(__file__))
loader = importlib.machinery.SourceFileLoader("d4a", os.path.join(here, "d4rkside-auto"))
spec = importlib.util.spec_from_loader("d4a", loader)
d4a = importlib.util.module_from_spec(spec)
loader.exec_module(d4a)


class T(unittest.TestCase):
    def cfg(self, text):
        p = tempfile.mktemp()
        open(p, "w").write(text)
        return d4a.settings(p)

    def test_off_listens_nowhere(self):
        self.assertIsNone(d4a.wanted(self.cfg("[auto]\nenabled = 0\ncar_networks = usb\n")))

    def test_usb_cable_is_ffs(self):
        w = d4a.wanted(self.cfg("[auto]\nenabled = 1\nconnection = usb\n"))
        self.assertEqual(w[:2], ("usb", d4a.FFS))

    def test_other_networks_are_not_cars(self):
        d4a.wifi_now = lambda: ("wlan0", "Home")
        d4a.ipv4 = lambda dev: "192.0.2.5"
        d4a.usb_network = lambda: None
        self.assertIsNone(d4a.wanted(self.cfg("[auto]\nenabled = 1\ncar_networks = MyCar\n")))
        w = d4a.wanted(self.cfg("[auto]\nenabled = 1\ncar_networks = MyCar, Home\n"))
        self.assertEqual(w[1], "tcp://192.0.2.5:5277")

    def test_wireless_dials_the_paired_car(self):
        def fake(*cmd):
            if cmd[1:] == ("devices", "Paired"):
                return "Device 00:11:22:33:44:55 Earbuds\nDevice 00:11:22:33:44:66 Car\n"
            if cmd[1:] == ("info", "00:11:22:33:44:66"):
                return "\tConnected: yes\n\tUUID: Vendor specific (4de17a00-52cb-11e6-bdf4-0800200c9a66)\n"
            return "\tConnected: yes\n\tUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n"
        old = d4a.run
        d4a.run = fake
        try:
            w = d4a.wanted(self.cfg("[auto]\nenabled = 1\nconnection = wireless\n"))
        finally:
            d4a.run = old
        self.assertEqual(w[0], "wpp")
        self.assertEqual(w[3], "00:11:22:33:44:66")
        self.assertNotIn("00:11", w[2])

    def test_wireless_without_a_car_listens_nowhere(self):
        old = d4a.run
        d4a.run = lambda *cmd: "Device 00:11:22:33:44:55 Earbuds\n" if cmd[1:] == ("devices", "Paired") else ""
        try:
            self.assertIsNone(d4a.wanted(self.cfg("[auto]\nenabled = 1\nconnection = wireless\n")))
        finally:
            d4a.run = old

    def test_peer_written_and_cleared(self):
        out = d4a.set_daemon("daemon:\n  transport: usb\n", "wpp", "tcp://127.0.0.1:5277", "00:11:22:33:44:66")
        self.assertIn("  transport: wpp\n", out)
        self.assertIn("  peer: 00:11:22:33:44:66\n", out)
        self.assertIn("  peer: \n", d4a.set_daemon(out, "usb", d4a.FFS))

    def test_daemon_block_keeps_the_rest(self):
        text = "daemon:\n  transport: usb\n  certs: x\nvideo:\n  encoder: software\n"
        out = d4a.set_daemon(text, "wireless", "tcp://192.0.2.5:5277")
        self.assertIn("  transport: wireless\n", out)
        self.assertIn("  listen: tcp://192.0.2.5:5277\n", out)
        self.assertIn("  certs: x\n", out)
        self.assertIn("video:\n  encoder: software\n", out)
        self.assertEqual(d4a.set_daemon(out, "wireless", "tcp://192.0.2.5:5277"), out)


class Music(unittest.TestCase):
    def test_music_section_added_and_kept(self):
        text = "daemon:\n  transport: usb\nmusic:\n  loopback: false\n  volume: 3\n"
        out = d4a.set_keys(text, "music", (("loopback", "true"), ("sink", "d4rkside-car")))
        self.assertIn("music:\n  loopback: true\n  volume: 3\n  sink: d4rkside-car\n", out)
        out2 = d4a.set_keys("daemon:\n  x: 1\n", "music", (("sink", "s"),))
        self.assertTrue(out2.endswith("music:\n  sink: s\n"))


class Audio(unittest.TestCase):
    def test_car_session_moves_audio_and_back(self):
        calls = []

        def fake(*cmd):
            calls.append(cmd)
            if cmd[1:] == ("get-default-sink",):
                return "speaker\n"
            if cmd[1:3] == ("list", "short") and cmd[3] == "sink-inputs":
                return "7\t5\tx\n8\t3\tx\n"
            if cmd[1:] == ("-f", "json", "list", "sink-inputs"):
                return json.dumps([{"index": 7, "sink": 5, "properties": {"application.name": "pear"}},
                                   {"index": 8, "sink": 3, "properties": {}},
                                   {"index": 9, "sink": 6, "properties": {"media.name": "call"}}])
            if cmd[1:3] == ("list", "short") and cmd[3] == "sinks":
                return "3\td4rkside-car\tx\n"
            return ""
        d4a.run = fake

        class P:
            stdout = iter(["x\n", "2026 video started\n", "2026 session ended - reopening\n"])

        d = d4a.Daemon()
        d.follow(P(), open(os.devnull, "w"))
        self.assertIn(("pactl", "set-default-sink", "d4rkside-car"), calls)
        self.assertIn(("pactl", "move-sink-input", "7", "d4rkside-car"), calls)
        self.assertIn(("pactl", "set-default-sink", "speaker"), calls)
        self.assertIn(("pactl", "move-sink-input", "8", "speaker"), calls)
        self.assertNotIn(("pactl", "move-sink-input", "8", "d4rkside-car"), calls)
        self.assertNotIn(("pactl", "move-sink-input", "9", "d4rkside-car"), calls)


    SINKS = "37\teffect_input.loudness\tx\n40\talsa_output.x.HiFi__Speaker__sink\tx\n44\td4rkside-car\tx\n"

    def pulse(self, default, sinks, inputs):
        """A sound server that keeps its default and what plays where."""
        state = {"default": default, "calls": []}

        def fake(*cmd):
            state["calls"].append(cmd)
            if cmd[1:] == ("get-default-sink",):
                return state["default"] + "\n"
            if cmd[1:2] == ("set-default-sink",):
                state["default"] = cmd[2]
            if cmd[1:] == ("list", "short", "sinks"):
                return sinks
            if cmd[1:] == ("-f", "json", "list", "sink-inputs"):
                return json.dumps(inputs)
            if cmd[1:2] == ("move-sink-input",):
                index = {n: i for i, n in d4a.sink_names(sinks).items()}
                for st in inputs:
                    if str(st["index"]) == cmd[2]:
                        st["sink"] = int(index[cmd[3]])
            return ""
        d4a.run = fake
        return state

    def test_sound_left_on_the_car_sink_with_no_car_goes_back_to_the_speaker(self):
        # As found: the default on the car's sink, the shell's sounds playing
        # into it, a call's own stream somewhere of its own, and no car.
        inputs = [{"index": 9, "sink": 44, "properties": {"media.role": "event", "application.name": "pacat"}},
                  {"index": 10, "sink": 44, "properties": {"media.name": "call"}}]
        state = self.pulse("d4rkside-car", self.SINKS, inputs)
        said = []
        d4a.say = said.append
        audio = d4a.CarAudio()
        self.assertTrue(audio.settle())
        self.assertEqual(state["default"], "alsa_output.x.HiFi__Speaker__sink")
        self.assertEqual(inputs[0]["sink"], 40, "what was playing into nothing plays on the speaker")
        self.assertEqual(inputs[1]["sink"], 44, "a call is left where the call put it")
        self.assertEqual(len(said), 1)
        # Put right, it has nothing more to do and nothing more to say.
        before = len([c for c in state["calls"] if c[1] in ("set-default-sink", "move-sink-input")])
        self.assertFalse(audio.settle())
        after = len([c for c in state["calls"] if c[1] in ("set-default-sink", "move-sink-input")])
        self.assertEqual((before, len(said)), (after, 1))

    def test_a_car_that_has_the_phone_keeps_its_sound(self):
        state = self.pulse("d4rkside-car", self.SINKS, [{"index": 9, "sink": 44, "properties": {}}])
        d4a.say = lambda msg: None
        audio = d4a.CarAudio()
        audio.saved = "alsa_output.x.HiFi__Speaker__sink"
        self.assertFalse(audio.settle())
        self.assertEqual(state["default"], "d4rkside-car")

    def test_the_speaker_is_next_in_line_behind_bluetooth(self):
        # Driven with the truck's Bluetooth as the output in use: it is put
        # back, with the speaker chosen just before it, so that the speaker
        # and not the car's sink is what the sound falls to when the truck
        # is left behind.
        sinks = self.SINKS + "50\tbluez_output.truck.1\tx\n"
        state = self.pulse("bluez_output.truck.1", sinks, [{"index": 9, "sink": 50, "properties": {}}])
        d4a.say = lambda msg: None
        audio = d4a.CarAudio()
        audio.on()
        self.assertEqual(state["default"], "d4rkside-car")
        audio.off()
        chosen = [c[2] for c in state["calls"] if c[1] == "set-default-sink"]
        self.assertEqual(chosen[-2:], ["alsa_output.x.HiFi__Speaker__sink", "bluez_output.truck.1"])

    def test_an_output_that_is_gone_is_not_gone_back_to(self):
        state = self.pulse("bluez_output.truck.1", self.SINKS + "50\tbluez_output.truck.1\tx\n", [])
        d4a.say = lambda msg: None
        audio = d4a.CarAudio()
        audio.on()
        # The truck's Bluetooth dropped during the drive.
        state2 = self.pulse("d4rkside-car", self.SINKS, [{"index": 9, "sink": 44, "properties": {}}])
        audio.off()
        self.assertEqual(state2["default"], "alsa_output.x.HiFi__Speaker__sink")
        self.assertNotIn(("pactl", "set-default-sink", "bluez_output.truck.1"), state2["calls"])

    def test_the_phone_output_is_bluetooth_music_then_the_speaker_never_the_effect(self):
        self.assertEqual(d4a.phone_sink(["effect_input.loudness", "alsa_output.x.HiFi__Earpiece__sink",
                                         "alsa_output.x.HiFi__Speaker__sink"]), "alsa_output.x.HiFi__Speaker__sink")
        self.assertEqual(d4a.phone_sink(["alsa_output.x.HiFi__Speaker__sink", "bluez_output.buds.1"]), "bluez_output.buds.1")
        self.assertEqual(d4a.phone_sink(["effect_input.loudness"]), "")

    def test_a_gadget_gone_before_any_car_restarts_the_daemon(self):
        d4a.run = lambda *cmd: ""
        ended = []

        class P:
            stdout = iter(["2026 handshake: waiting for version request\n",
                           "2026 ffs ep0 event: UNBIND (enable never-enabled hu_bytes=false)\n"])

            def terminate(self):
                ended.append(True)

        d = d4a.Daemon()
        d.follow(P(), open(os.devnull, "w"))
        self.assertEqual(ended, [True], "the stuck daemon is ended")
        self.assertTrue(d.restart, "and started again for the next gadget")


if __name__ == "__main__":
    unittest.main()
