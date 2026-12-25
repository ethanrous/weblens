import json
import numpy as np
import pytest
from PIL import Image
import main


@pytest.fixture
def client():
    main.app.config["TESTING"] = True
    return main.app.test_client()


def test_encode_text_returns_plain_and_image_vectors(client):
    resp = client.post("/encode-text", json={"text": "soc2"})
    assert resp.status_code == 200
    body = json.loads(resp.data)
    assert len(body["text_features"]) == main.EMBEDDING_DIM
    assert len(body["image_query_features"]) == main.EMBEDDING_DIM
    # The plain and prompted encodings must differ — that is the whole point.
    assert body["text_features"] != body["image_query_features"]


@pytest.mark.parametrize("body", [{}, {"text": ""}, {"text": None}, {"text": 5}, {"text": ["soc2"]}, None, ["text"]])
def test_encode_text_rejects_invalid_text(client, body):
    resp = client.post("/encode-text", data=json.dumps(body), content_type="application/json")
    assert resp.status_code == 400
    assert "error" in resp.get_json()


@pytest.mark.parametrize("size", [(5000, 1), (1, 5000)])
def test_encode_crops_thin_images(client, monkeypatch, tmp_path, size):
    path = tmp_path / "thin.png"
    Image.new("RGB", size).save(path)
    encoded = []
    monkeypatch.setattr(main.model, "encode_image", lambda images, **_: encoded.extend(images) or np.ones((1, 1)))

    assert client.get("/encode", query_string={"img-path": str(path)}).status_code == 200
    assert max(encoded[0].size) == main.MAX_ASPECT_RATIO
