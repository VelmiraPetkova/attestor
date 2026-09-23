FROM python:3.12-slim

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY server.py .
COPY smoke_test.py .

# Data files mounted at runtime:
#   /data/sales.parquet
#   /data/commission_rates.csv
# Mapping file mounted at runtime:
#   /config/mapping.yaml  (MAPPING_FILE env var, default)
#
# No data is baked into this image.

EXPOSE 8080
CMD ["python", "server.py"]
