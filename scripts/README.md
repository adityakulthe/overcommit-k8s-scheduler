# Scripts Directory

This directory contains automation scripts for the project.

## generate_images.py

Converts HTML result files from `results_plot/` to PNG images in `results_images/`.

### Local Usage

```bash
# Install dependencies
pip install -r scripts/requirements.txt

# Install Playwright browsers
playwright install chromium

# Run the script
python scripts/generate_images.py
```

### Automated Usage

The script runs automatically via GitHub Actions whenever:
- HTML files in `results_plot/` are modified
- The script itself is updated
- The workflow is manually triggered

See `.github/workflows/generate-result-images.yml` for the automation configuration.

### Output

- Generates PNG images in `results_images/` directory
- Images are automatically committed and pushed by GitHub Actions
- Images are embedded in the main README.md

### Requirements

- Python 3.11+
- Playwright (for headless browser rendering)
- Chromium browser (installed via Playwright)