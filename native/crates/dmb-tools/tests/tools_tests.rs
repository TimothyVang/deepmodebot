use std::collections::{BTreeMap, BTreeSet};

use chrono::NaiveDate;
use dmb_gate_rules::{motion_craft::MOTION_CRAFT_RULES, ui_craft::{UI_CRAFT_RULES, UI_PROJECT_RULES}};
use dmb_tools::repo_ops::{self, Catalog, REPO_REFERENCES_JSON};
use serde_json::Value;

#[test]
fn frontend_motion_100_catalog_crosslinks_and_consumer() {
    let mirror = include_str!(concat!(env!("CARGO_MANIFEST_DIR"), "/../../../plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json"));
    assert_eq!(REPO_REFERENCES_JSON, mirror);
    let data: Value = serde_json::from_str(REPO_REFERENCES_JSON).unwrap();
    let repos = data["repos"].as_object().unwrap();
    let mut expected: BTreeMap<&str, BTreeSet<&str>> = BTreeMap::new();
    for rule in UI_CRAFT_RULES.iter().chain(UI_PROJECT_RULES) {
        for &repo in rule.sources {
            expected.entry(repo).or_default().insert(rule.id);
        }
    }
    for rule in MOTION_CRAFT_RULES {
        for &repo in rule.sources {
            if repo != "Vincentwei1021/video-shotcraft" {
                expected.entry(repo).or_default().insert(rule.id);
            }
        }
    }
    assert_eq!(expected.len(), 100);
    let cohort: BTreeMap<_, _> = repos.iter()
        .filter(|(_, value)| value["cohort"] == "frontend-motion-100")
        .map(|(name, value)| (name.as_str(), value))
        .collect();
    assert_eq!(cohort.len(), 100);
    let mut github_ids = BTreeSet::new();
    for (repo, rules) in &expected {
        let entry = cohort.get(*repo).unwrap_or_else(|| panic!("missing {repo}"));
        let id = entry["github_id"].as_u64().filter(|id| *id > 0).unwrap();
        assert!(github_ids.insert(id), "duplicate GitHub id for {repo}");
        let actual: BTreeSet<_> = entry["enforces"].as_array().unwrap().iter()
            .map(|v| v.as_str().unwrap()).collect();
        assert_eq!(&actual, rules, "rule associations for {repo}");
        assert!(!entry["topics"].as_array().unwrap().is_empty());
        assert!(!entry["caution"].as_str().unwrap().is_empty());
        let sources = entry["sources"].as_array().unwrap();
        assert!(!sources.is_empty());
        let prefix = format!("https://github.com/{repo}/");
        assert!(sources.iter().all(|s| s.as_str().is_some_and(|s| s.starts_with(&prefix))), "source identity for {repo}");
    }
    for (repo, id) in [
        ("testing-library/testing-library-docs", 163549691),
        ("withastro/docs", 377377122),
        ("mattdesl/canvas-sketch-util", 144850393),
        ("mdn/browser-compat-data", 55001853),
    ] {
        assert_eq!(repos[repo]["github_id"].as_u64(), Some(id));
    }
    assert!(repos.contains_key("Vincentwei1021/video-shotcraft"));

    let mut catalog = Catalog::default();
    let date = NaiveDate::from_ymd_opt(2026, 12, 7).unwrap();
    assert_eq!(repo_ops::merge_reference_library(&mut catalog, date).unwrap(), repos.len());
    for repo in expected.keys() {
        let entry = &catalog.repos[*repo];
        let source = &repos[*repo];
        let reference = entry.reference.as_ref().unwrap();
        assert_eq!(entry.github_id, source["github_id"].as_u64());
        assert_eq!(reference.github_id, entry.github_id);
        assert_eq!(reference.reviewed, "2026-12-07");
        assert!(reference.archive.is_empty(), "do not attribute the older cohort's archive to {repo}");
        assert_eq!(reference.sources.len(), source["sources"].as_array().unwrap().len());
        assert!(entry.seen_in.iter().any(|s| s == "reference-library"));
    }
    let query = vec!["canvas-sketch-util".to_string()];
    assert!(repo_ops::search_catalog(&catalog, &query, 100).iter().any(|e| e.name == "mattdesl/canvas-sketch-util"));
    let entry = catalog.repos.get_mut("withastro/docs").unwrap();
    entry.github_id = Some(1);
    entry.reference = None;
    repo_ops::merge_reference_library(&mut catalog, date).unwrap();
    let entry = &catalog.repos["withastro/docs"];
    assert_eq!(entry.github_id, Some(1));
    assert!(entry.reference.is_none(), "do not attach metadata to a conflicting GitHub identity");
}
