#!/usr/bin/env python3
"""
Generate PNG images from HTML result files using Playwright.
This script converts all HTML files in results_plot/ to PNG images.
"""

import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright

def convert_html_to_png(html_path: Path, output_path: Path, width: int = 1200, height: int = 800):
    """Convert an HTML file to PNG using Playwright."""
    print(f"Converting {html_path.name} to PNG...")
    
    with sync_playwright() as p:
        browser = p.chromium.launch()
        page = browser.new_page(viewport={'width': width, 'height': height})
        
        # Load the HTML file
        page.goto(f'file://{html_path.absolute()}')
        
        # Wait for any dynamic content to load
        page.wait_for_load_state('networkidle')
        page.wait_for_timeout(2000)  # Additional wait for charts to render
        
        # Take screenshot
        page.screenshot(path=str(output_path), full_page=True)
        
        browser.close()
    
    print(f"✓ Created {output_path.name}")

def main():
    # Define paths
    script_dir = Path(__file__).parent
    project_root = script_dir.parent
    results_dir = project_root / 'results_plot'
    output_dir = project_root / 'results_images'
    
    # Create output directory if it doesn't exist
    output_dir.mkdir(exist_ok=True)
    
    # Find all HTML files
    html_files = sorted(results_dir.glob('*.html'))
    
    if not html_files:
        print("No HTML files found in results_plot/")
        sys.exit(1)
    
    print(f"Found {len(html_files)} HTML files to convert\n")
    
    # Convert each HTML file to PNG
    for html_file in html_files:
        output_file = output_dir / f"{html_file.stem}.png"
        try:
            convert_html_to_png(html_file, output_file)
        except Exception as e:
            print(f"✗ Error converting {html_file.name}: {e}")
            continue
    
    print(f"\n✓ All images generated in {output_dir}/")
    print("\nGenerated images:")
    for img in sorted(output_dir.glob('*.png')):
        print(f"  - {img.name}")

if __name__ == '__main__':
    main()

# Made with Bob
