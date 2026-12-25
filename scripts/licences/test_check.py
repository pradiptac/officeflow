import unittest

from check import verdict


class Verdict(unittest.TestCase):
    def test_expressions(self):
        for licence, want in {
            "MIT": "allowed", "(MIT AND Zlib)": "allowed", "MIT/X11": "allowed",
            "MPL-2.0": "conditional", "LGPL-3.0-or-later": "conditional", "Apache-2.0 AND MPL-2.0": "conditional",
            "AGPL-3.0": "refused", "GPL-2.0-only": "refused", "SSPL-1.0": "refused",
            "MIT OR GPL-2.0-only": "allowed", "MIT AND GPL-2.0-only": "refused",
            "(MIT OR GPL-3.0-only) AND BSD-3-Clause": "allowed", "(MIT AND GPL-3.0-only) OR AGPL-3.0": "refused",
            "EPL-2.0 OR GPL-2.0-only WITH Classpath-exception-2.0": "conditional",
            "Something New": "unknown", "MIT AND Something New": "unknown",
        }.items():
            with self.subTest(licence):
                self.assertEqual(verdict(licence), want)


if __name__ == "__main__":
    unittest.main()
