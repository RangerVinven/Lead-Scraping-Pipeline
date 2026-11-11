#!/usr/bin/env python3
"""
Generate Industry-Specific Query Lists for Winter Gritting Campaigns.

This script combines each target industry with all specified locations to produce
individual query files (e.g. queries/care_homes.txt, queries/car_dealerships.txt).
This allows running targeted scraping jobs where AI icebreakers and cold emails
can be custom tailored to each specific industry.
"""

import os
import re
from pathlib import Path

# Target locations provided for the campaign
TOWNS = [
    "Peterborough",
    "Holbeach",
    "Spalding",
    "Wisbech",
    "King's Lynn",
    "Boston",
    "Bourne",
    "Oakham",
]

# Commercial industries that need winter gritting & snow clearance
INDUSTRIES = [
    {
        "id": "care_homes",
        "name": "Care Homes & Assisted Living",
        "query_pattern": "care homes",
        "description": "High duty of care for elderly/vulnerable residents and visitors.",
    },
    {
        "id": "day_nurseries",
        "name": "Day Nurseries & Early Years",
        "query_pattern": "day nurseries",
        "description": "7:30 AM drop-offs; parent & child slip/fall liability.",
    },
    {
        "id": "private_schools",
        "name": "Private & Independent Schools",
        "query_pattern": "private schools",
        "description": "Large campus grounds, drop-off roads, and pedestrian safety.",
    },
    {
        "id": "car_dealerships",
        "name": "Car Dealerships & Showrooms",
        "query_pattern": "car dealerships",
        "description": "Massive outdoor forecourts, vehicle movement, and customer footfall.",
    },
    {
        "id": "haulage_companies",
        "name": "Haulage & Transport Depots",
        "query_pattern": "haulage companies",
        "description": "40-tonne HGVs, icy loading ramps, and 24/7 delivery schedules.",
    },
    {
        "id": "logistics_companies",
        "name": "Logistics & Distribution Warehouses",
        "query_pattern": "logistics companies",
        "description": "Courier dispatch, yard traction, and shift worker safety.",
    },
    {
        "id": "food_processing",
        "name": "Food Processing & Packhouses",
        "query_pattern": "food processing",
        "description": "Major regional industry; 24/7 factory shift turnarounds & loading bays.",
    },
    {
        "id": "industrial_estates",
        "name": "Industrial Estates",
        "query_pattern": "industrial estate",
        "description": "Multi-unit commercial developments with shared access roads.",
    },
    {
        "id": "builders_merchants",
        "name": "Builders Merchants & Trade Counters",
        "query_pattern": "builders merchants",
        "description": "Early morning 6:30 AM trades vans, yard loading, and heavy flatbeds.",
    },
    {
        "id": "business_parks",
        "name": "Business Parks & Commercial Offices",
        "query_pattern": "business park",
        "description": "Corporate car parks, commuter arrivals, and facilities compliance.",
    },
    {
        "id": "retail_parks",
        "name": "Retail Parks & Shopping Centres",
        "query_patterns": ["retail park", "shopping centre"],
        "description": "High-footfall customer car parks, retail store deliveries, and public slip-and-fall liability.",
    },
    {
        "id": "commercial_property_management",
        "name": "Commercial Property Management & Factors",
        "query_pattern": "commercial property management",
        "description": "Gatekeepers who manage dozens of commercial sites & retail parks.",
    },
    {
        "id": "medical_centres",
        "name": "Medical & Health Centres",
        "query_pattern": "medical centres",
        "description": "Injured, sick, and mobility-impaired patients entering premises.",
    },
    {
        "id": "dental_practices",
        "name": "Dental Practices",
        "query_pattern": "dental practices",
        "description": "Private practices with customer parking & morning appointments.",
    },
    {
        "id": "hotels",
        "name": "Hotels & Country Clubs",
        "query_pattern": "hotels",
        "description": "24/7 guest check-ins, early delivery trucks, and high expectations.",
    },
    {
        "id": "gyms",
        "name": "Gyms & 24/7 Fitness Centres",
        "query_pattern": "gyms",
        "description": "Peak footfall starts at 5:30 AM in dark, freezing conditions.",
    },
    {
        "id": "funeral_directors",
        "name": "Funeral Directors & Memorial Services",
        "query_pattern": "funeral directors",
        "description": "High duty of care for elderly/grieving mourners; zero tolerance for icy pathways.",
    },
    {
        "id": "plant_hire",
        "name": "Plant Hire & Tool Hire Depots",
        "query_pattern": "plant hire",
        "description": "Heavy machinery, low-loader trailer ramps, and 6:30 AM dispatch safety.",
    },
    {
        "id": "agricultural_machinery",
        "name": "Agricultural Machinery Dealerships",
        "query_pattern": "agricultural machinery",
        "description": "Massive tractor and implement display forecourts, workshop bays, and farm traffic.",
    },
    {
        "id": "commercial_vehicle_repairs",
        "name": "Commercial Vehicle & HGV Garages",
        "query_pattern": "commercial vehicle repairs",
        "description": "44t lorry maneuvers, icy wash-bay runoff sheets, and inspection pit approaches.",
    },
    {
        "id": "skip_hire",
        "name": "Skip Hire & Waste Transfer Yards",
        "query_pattern": "skip hire",
        "description": "32t tipper fleets, weighbridge frost hazards, and early morning skip deliveries.",
    },
    {
        "id": "forklift_hire",
        "name": "Forklift & Material Handling Depots",
        "query_pattern": "forklift hire",
        "description": "Outdoor forklift storage, solid rubber tyre slip risks, and equipment sales.",
    },
]


def clean_filename(name: str) -> str:
    """Format string for clean filenames."""
    name = name.lower().replace("&", "and")
    return re.sub(r"[^a-z0-9_]+", "_", name).strip("_")


def generate_queries(output_dir: str = "queries"):
    out_path = Path(output_dir)
    out_path.mkdir(parents=True, exist_ok=True)

    all_queries = []
    manifest = []

    print(f"Generating query lists for {len(INDUSTRIES)} industries across {len(TOWNS)} towns...")
    print(f"Target Output Directory: {out_path.resolve()}\n")

    for ind in INDUSTRIES:
        ind_queries = []
        patterns = ind.get("query_patterns") or [ind.get("query_pattern")]
        for pat in patterns:
            for town in TOWNS:
                # Query format: "{industry} in {town}"
                query = f"{pat} in {town}"
                ind_queries.append(query)
                all_queries.append(query)

        filename = f"{ind['id']}.txt"
        file_path = out_path / filename

        with open(file_path, "w", encoding="utf-8") as f:
            for q in ind_queries:
                f.write(f"{q}\n")

        manifest.append({
            "name": ind["name"],
            "filename": filename,
            "count": len(ind_queries),
            "description": ind["description"],
        })
        print(f"  [+] {ind['name']:<35} -> {filename:<32} ({len(ind_queries)} queries)")

    # Also generate a master file with all queries combined
    master_file = out_path / "all_queries.txt"
    with open(master_file, "w", encoding="utf-8") as f:
        for q in all_queries:
            f.write(f"{q}\n")

    print(f"\n  [★] Master combined list -> all_queries.txt ({len(all_queries)} total queries)")

    # Generate a helpful index file
    index_file = out_path / "README.txt"
    with open(index_file, "w", encoding="utf-8") as f:
        f.write("WINTER GRITTING CAMPAIGN QUERIES\n")
        f.write("================================\n\n")
        f.write(f"Locations covered ({len(TOWNS)}): {', '.join(TOWNS)}\n\n")
        f.write("Files generated per industry:\n")
        f.write("-----------------------------\n")
        for item in manifest:
            f.write(f"• {item['filename']:<32} - {item['name']} ({item['count']} queries)\n")
            f.write(f"  Angle: {item['description']}\n\n")
        f.write(f"• all_queries.txt                 - All {len(all_queries)} queries combined.\n")

    print(f"  [i] Campaign README written to {index_file}")
    print("\nGeneration complete!")


if __name__ == "__main__":
    generate_queries()
