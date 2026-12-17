"""Deployment contract for metrics persistence in the read-only scratch image."""

from pathlib import Path

import pytest
import yaml


ROOT = Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def compose():
    return yaml.safe_load((ROOT / "docker-compose.yml").read_text(encoding="utf-8"))


def test_service_keeps_container_hardening(compose):
    service = compose["services"]["ektevalgomat"]
    assert service["read_only"] is True
    assert "ALL" in service["cap_drop"]
    assert "no-new-privileges:true" in service["security_opt"]


def test_service_enables_metrics_persistence(compose):
    service = compose["services"]["ektevalgomat"]
    assert "METRICS_PATH=/data/metrics.jsonl" in service.get("environment", [])


def test_service_mounts_the_named_metrics_volume(compose):
    service = compose["services"]["ektevalgomat"]
    assert "ektevalgomat_metrics:/data" in service.get("volumes", [])
    assert "ektevalgomat_metrics" in compose.get("volumes", {})


@pytest.fixture(scope="module")
def dockerfile_stages():
    dockerfile = (ROOT / "Dockerfile").read_text(encoding="utf-8")
    builder, scratch, runtime = dockerfile.partition("\nFROM scratch\n")
    assert scratch, "the runtime stage must use FROM scratch"
    return builder.splitlines(), runtime.splitlines()


def test_builder_prepares_metrics_directory_for_server_user(dockerfile_stages):
    builder, _ = dockerfile_stages
    assert "RUN install -d -m 0755 -o 65532 -g 65532 /out/data" in builder


def test_scratch_image_copies_metrics_directory_with_server_ownership(dockerfile_stages):
    _, runtime = dockerfile_stages
    assert "USER 65532:65532" in runtime
    assert "COPY --from=builder --chown=65532:65532 /out/data /data" in runtime
