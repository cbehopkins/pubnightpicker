import { useEffect, useState } from "react";
import { Alert, Button, Card, Form } from "react-bootstrap";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { getUserFacingErrorMessage } from "../../permissions";

export default function GroupProperties() {
    const [groups, setGroups] = useState([]);
    const [groupId, setGroupId] = useState("");
    const [template, setTemplate] = useState("");
    const [savedTemplate, setSavedTemplate] = useState("");
    const [locations, setLocations] = useState([]);
    const [historicalLocation, setHistoricalLocation] = useState(null);
    const [defaultLocationID, setDefaultLocationID] = useState("");
    const [savedDefaultLocationID, setSavedDefaultLocationID] = useState("");
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [error, setError] = useState("");

    const loadGroups = async () => {
        setLoading(true);
        setError("");
        try {
            const payload = await requestLastOrders("api/groups", { method: "GET", allowAnonymous: true });
            const loaded = Array.isArray(payload?.groups) ? payload.groups : [];
            setGroups(loaded);
            const initial = loaded.find((group) => group.name === "ampubnight") ?? loaded[0];
            setGroupId(initial?.id ?? "");
        } catch (loadError) {
            setError(getUserFacingErrorMessage(loadError, "Unable to load Groups."));
        } finally {
            setLoading(false);
        }
    };

    useEffect(() => {
        void loadGroups();
        const loadLocations = async () => {
            try {
                const payload = await requestLastOrders("api/locations", { method: "GET", allowAnonymous: true });
                setLocations(Array.isArray(payload?.locations) ? payload.locations : []);
            } catch (loadError) {
                setError(getUserFacingErrorMessage(loadError, "Unable to load Locations."));
            }
        };
        void loadLocations();
    }, []);

    useEffect(() => {
        if (!groupId) {
            setTemplate("");
            setSavedTemplate("");
            return;
        }
        let active = true;
        const loadSettings = async () => {
            setLoading(true);
            setError("");
            try {
                const payload = await requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/settings`, { method: "GET" });
                if (!active) return;
                const value = typeof payload?.meet_complete_template === "string" ? payload.meet_complete_template : "";
                const defaultID = typeof payload?.default_location_id === "string" ? payload.default_location_id : "";
                setTemplate(value);
                setSavedTemplate(value);
                setDefaultLocationID(defaultID);
                setSavedDefaultLocationID(defaultID);
            } catch (loadError) {
                if (!active) return;
                setTemplate("");
                setSavedTemplate("");
                setDefaultLocationID("");
                setSavedDefaultLocationID("");
                setError(getUserFacingErrorMessage(loadError, "Unable to load this Group's properties."));
            } finally {
                if (active) setLoading(false);
            }
        };
        void loadSettings();
        return () => { active = false; };
    }, [groupId]);

    useEffect(() => {
        if (!defaultLocationID || locations.some((location) => location.id === defaultLocationID)) {
            setHistoricalLocation(null);
            return;
        }
        let active = true;
        const loadHistoricalLocation = async () => {
            try {
                const payload = await requestLastOrders(`api/locations/${encodeURIComponent(defaultLocationID)}`, { method: "GET", allowAnonymous: true });
                if (active && payload?.deleted_at) setHistoricalLocation(payload);
                else if (active) setHistoricalLocation(null);
            } catch {
                if (active) setHistoricalLocation(null);
            }
        };
        void loadHistoricalLocation();
        return () => { active = false; };
    }, [defaultLocationID, locations]);

    const dirty = template !== savedTemplate || defaultLocationID !== savedDefaultLocationID;

    const discard = () => {
        if (dirty && !window.confirm("Discard unsaved changes?")) return;
        setTemplate(savedTemplate);
        setDefaultLocationID(savedDefaultLocationID);
        setError("");
    };

    const save = async (event) => {
        event.preventDefault();
        if (!groupId) return;
        setSaving(true);
        setError("");
        try {
            const body = {};
            if (template !== savedTemplate) body.meet_complete_template = template;
            if (defaultLocationID !== savedDefaultLocationID) body.default_location_id = defaultLocationID || null;
            const payload = await requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/settings`, {
                method: "PATCH",
                body,
            });
            const value = typeof payload?.meet_complete_template === "string" ? payload.meet_complete_template : template;
            const defaultValue = typeof payload?.default_location_id === "string" ? payload.default_location_id : (payload?.default_location_id === null ? "" : defaultLocationID);
            setTemplate(value);
            setSavedTemplate(value);
            setDefaultLocationID(defaultValue);
            setSavedDefaultLocationID(defaultValue);
        } catch (saveError) {
            setError(getUserFacingErrorMessage(saveError, "Unable to save Group properties."));
        } finally {
            setSaving(false);
        }
    };

    return (
        <div>
            {error && <Alert variant="danger">{error}</Alert>}
            <Card>
                <Card.Header>Group properties</Card.Header>
                <Card.Body>
                    <Form onSubmit={save}>
                        <Form.Group className="mb-3" controlId="group-properties-group">
                            <Form.Label>Group</Form.Label>
                            <Form.Select value={groupId} onChange={(event) => setGroupId(event.target.value)} disabled={loading || saving}>
                                {groups.map((group) => <option key={group.id} value={group.id}>{group.name}</option>)}
                            </Form.Select>
                        </Form.Group>
                        <Form.Group className="mb-3" controlId="group-properties-location">
                            <Form.Label>Default Location</Form.Label>
                            <Form.Select value={defaultLocationID} onChange={(event) => setDefaultLocationID(event.target.value)} disabled={loading || saving || !groupId}>
                                <option value="">None</option>
                                {locations.map((location) => <option key={location.id} value={location.id}>{location.name}</option>)}
                                {historicalLocation && <option value={historicalLocation.id}>{historicalLocation.name} (deleted)</option>}
                            </Form.Select>
                        </Form.Group>
                        <Form.Group className="mb-3" controlId="group-properties-template">
                            <Form.Label>Meet Complete Template</Form.Label>
                            <Form.Control
                                as="textarea"
                                rows={8}
                                value={template}
                                onChange={(event) => setTemplate(event.target.value)}
                                disabled={loading || saving || !groupId}
                            />
                        </Form.Group>
                        {dirty && <p className="text-body-secondary mb-3">Unsaved changes</p>}
                        <div className="d-flex gap-2">
                            <Button type="submit" disabled={loading || saving || !groupId || !dirty}>Save changes</Button>
                            <Button type="button" variant="secondary" onClick={discard} disabled={loading || saving || !dirty}>Discard changes</Button>
                        </div>
                    </Form>
                </Card.Body>
            </Card>
        </div>
    );
}
