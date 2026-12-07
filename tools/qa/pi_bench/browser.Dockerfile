FROM mcr.microsoft.com/playwright/python@sha256:a7f6cf3ae520c9d670ad956572c13747ed5abdbba5123a01526f873ed1662528
RUN python -m pip install --no-cache-dir --only-binary=:all: playwright==1.56.0 pyee==13.0.0 greenlet==3.2.4 typing-extensions==4.15.0
