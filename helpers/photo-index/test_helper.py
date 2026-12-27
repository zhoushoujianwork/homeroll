"""Offline checks for the installed model cache. No user's photos required."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import numpy as np
from PIL import Image
import pillow_heif

HELPER = Path(__file__).with_name("homeroll-photo-index")
ASTRONAUT = os.getenv("HOMEROLL_TEST_ASTRONAUT")


def image(path):
    return {"op": "image", "path": str(path)}


def run(*requests):
    data = "".join(json.dumps(r) + "\n" for r in requests)
    p = subprocess.run([HELPER], input=data, capture_output=True, timeout=120,
                       check=True, text=True)
    return [json.loads(line) for line in p.stdout.splitlines()]


class OfflineHelper(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        pillow_heif.register_heif_opener()

    def test_request_boundary(self):
        src = self.root / "photo.png"
        Image.new("RGB", (48, 32)).save(src)
        link = self.root / "link"
        link.symlink_to(src)
        library = self.root / "photos.photoslibrary"
        library.mkdir()
        private = library / "photo.png"
        private.write_bytes(src.read_bytes())
        damaged = self.root / "damaged.jpg"
        damaged.write_text("unreadable")
        status = {"op": "status"}
        self.assertEqual(run(status, image(link), image(private), image(damaged),
                             image("relative"), {"op": "text", "text": " "}, None, status),
                         [{"ready": True}] + [{"error": "decode"}] * 4 +
                         [{"error": "request"}] * 2 + [{"ready": True}])

    def check_unit_vector(self, vec, dim):
        self.assertEqual(len(vec), dim)
        self.assertAlmostEqual(np.linalg.norm(vec), 1, places=5)

    def test_chinese_semantics(self):
        red, green = self.root / "a.heic", self.root / "b.png"
        Image.new("RGB", (160, 192), "#ff0000").save(red)
        Image.new("RGB", (160, 192), "#00ff00").save(green)
        r, g, qr, qg = run(image(red), image(green), {"op": "text", "text": "红色背景"},
                           {"op": "text", "text": "绿色背景"})
        for result in (r, g, qr, qg):
            self.check_unit_vector(result["vector"], 768)
        self.assertEqual((r["faces"], g["faces"]), ([], []))
        visual, = run({"op": "visual", "path": str(red)})
        self.assertEqual(set(visual), {"vector"})
        np.testing.assert_allclose(visual["vector"], r["vector"], atol=1e-6)
        for query, expected, other in ((qr, r, g), (qg, g, r)):
            self.assertGreater(np.dot(query["vector"], expected["vector"]),
                               np.dot(query["vector"], other["vector"]))

    @unittest.skipUnless(ASTRONAUT, "optional public NASA astronaut fixture")
    def test_face_alignment_and_exif(self):
        path = Path(ASTRONAUT).resolve()
        self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),
                         "88431cd9653ccd539741b555fb0a46b61558b301d4110412b5bc28b5e3ea6cb5")
        original = Image.open(path)
        rotated = original.transpose(Image.Transpose.ROTATE_90)
        exif = rotated.getexif()
        exif[274] = 6
        rotated.save(self.root / "rotated.jpg", exif=exif)
        pair = Image.new("RGB", (1024, 512))
        pair.paste(original, (0, 0))
        pair.paste(original, (512, 0))
        pair.save(self.root / "pair.heic")
        results = run(image(path), image(self.root / "rotated.jpg"), image(self.root / "pair.heic"))
        self.assertEqual([len(r["faces"]) for r in results], [1, 1, 2])
        reference = results[0]["faces"][0]
        np.testing.assert_allclose(results[1]["faces"][0]["box"], reference["box"], atol=.02)
        for result in results:
            for face in result["faces"]:
                self.check_unit_vector(face["vector"], 128)
                x, y, w, h = face["box"]
                self.assertTrue(0 <= x < x + w <= 1 and 0 <= y < y + h <= 1)
                self.assertGreater(np.dot(reference["vector"], face["vector"]), .85)


if __name__ == "__main__":
    unittest.main()
