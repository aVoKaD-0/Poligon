FROM python:3.12-slim
WORKDIR /app
COPY pyproject.toml ./
COPY src ./src
RUN pip install --no-cache-dir ".[worker]" && useradd --system --uid 65532 poligon && install -d -o poligon /data
USER poligon
ENV PYTHONUNBUFFERED=1
ENTRYPOINT ["python", "-m", "poligon_intelligence.cli"]
