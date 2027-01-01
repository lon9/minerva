import unittest
from unittest import mock

import kind


class RegisterTest(unittest.TestCase):
    def test_waits_and_tries_again_when_the_registration_limit_is_reached(self):
        limited = (429, "", "Too Many Requests")
        created = (201, "", '{"client_id":"c1"}')

        with mock.patch.object(kind, "_send", side_effect=[limited, created]), \
                mock.patch.object(kind.time, "sleep") as sleep:
            self.assertEqual(kind.register_mcp_client(), "c1")

        sleep.assert_called_once_with(kind.REGISTER_RETRY_SECONDS)


if __name__ == "__main__":
    unittest.main()
