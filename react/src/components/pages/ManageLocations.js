import { useEffect, useMemo, useState } from "react";
import { Alert, Button, Card, Form, Table } from "react-bootstrap";
import { LastOrdersApiError, requestLastOrders } from "../../utils/lastOrdersApi";
import { getUserFacingErrorMessage } from "../../permissions";

export function normalizeLocationName(value) {
    return String(value ?? "")
        .normalize("NFKC")
        .trim()
        .toLocaleUpperCase("und")
        .toLocaleLowerCase("und");
}

export function validateLocationName(name, locations, editingId = null) {
    const trimmed = String(name ?? "").trim();
    if (!trimmed) return "Location name is required.";
    const normalized = normalizeLocationName(trimmed);
    if (normalized === "all") return 'The name "all" is reserved.';
    if (locations.some((location) => location.id !== editingId && normalizeLocationName(location.name) === normalized)) {
        return "A Location with this name already exists, including deleted Locations.";
    }
    return null;
}

function absoluteOptionalURL(value) {
    const trimmed = String(value ?? "").trim();
    if (!trimmed) return null;
    try {
        const url = new URL(trimmed);
        if (url.protocol !== "http:" && url.protocol !== "https:") return false;
        return trimmed;
    } catch {
        return false;
    }
}

export default function ManageLocations() {
    const [locations, setLocations] = useState([]);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState("");
    const [saving, setSaving] = useState(false);
    const [name, setName] = useState("");
    const [mapURL, setMapURL] = useState("");
    const [editingId, setEditingId] = useState(null);

    const loadLocations = async () => {
        setLoading(true);
        setError("");
        try {
            const payload = await requestLastOrders("api/locations", { method: "GET", allowAnonymous: true });
            setLocations(Array.isArray(payload?.locations) ? payload.locations : []);
        } catch (loadError) {
            setError(getUserFacingErrorMessage(loadError, "Unable to load Locations."));
        } finally {
            setLoading(false);
        }
    };

    useEffect(() => {
        void loadLocations();
    }, []);

    const sortedLocations = useMemo(() => [...locations].sort((left, right) =>
        normalizeLocationName(left.name).localeCompare(normalizeLocationName(right.name)) || left.id.localeCompare(right.id)
    ), [locations]);

    const immediateNameError = name.trim() ? validateLocationName(name, locations, editingId) : "";

    const resetForm = () => {
        setEditingId(null);
        setName("");
        setMapURL("");
        setError("");
    };

    const beginEdit = (location) => {
        setEditingId(location.id);
        setName(location.name);
        setMapURL(location.map_url ?? "");
        setError("");
    };

    const saveLocation = async (event) => {
        event.preventDefault();
        const nameError = validateLocationName(name, locations, editingId);
        if (nameError) {
            setError(nameError);
            return;
        }
        const normalizedMapURL = absoluteOptionalURL(mapURL);
        if (normalizedMapURL === false) {
            setError("Map URL must be an absolute HTTP or HTTPS URL.");
            return;
        }

        setSaving(true);
        setError("");
        try {
            const body = editingId
                ? { name: name.trim(), map_url: normalizedMapURL }
                : { name: name.trim(), ...(normalizedMapURL ? { map_url: normalizedMapURL } : {}) };
            const payload = await requestLastOrders(editingId ? `api/locations/${encodeURIComponent(editingId)}` : "api/locations", {
                method: editingId ? "PATCH" : "POST",
                body,
            });
            if (payload?.id) {
                setLocations((current) => editingId
                    ? current.map((location) => location.id === payload.id ? payload : location)
                    : [...current, payload]);
            }
            resetForm();
        } catch (saveError) {
            setError(saveError instanceof LastOrdersApiError
                ? getUserFacingErrorMessage(saveError, "Unable to save this Location.")
                : "Unable to save this Location.");
        } finally {
            setSaving(false);
        }
    };

    const tombstoneLocation = async (location) => {
        if (!window.confirm(`Tombstone ${location.name}? It will remain available to historical views.`)) return;
        setSaving(true);
        setError("");
        try {
            await requestLastOrders(`api/locations/${encodeURIComponent(location.id)}`, { method: "DELETE" });
            setLocations((current) => current.filter((item) => item.id !== location.id));
            if (editingId === location.id) resetForm();
        } catch (deleteError) {
            setError(getUserFacingErrorMessage(deleteError, "Unable to tombstone this Location."));
        } finally {
            setSaving(false);
        }
    };

    return (
        <div>
            {error && <Alert variant="danger">{error}</Alert>}
            <Card className="mb-3">
                <Card.Header>{editingId ? "Edit Location" : "Create Location"}</Card.Header>
                <Card.Body>
                    <Form onSubmit={saveLocation}>
                        <Form.Group className="mb-3" controlId="location-name">
                            <Form.Label>Name</Form.Label>
                            <Form.Control
                                value={name}
                                onChange={(event) => setName(event.target.value)}
                                isInvalid={Boolean(name.trim() && immediateNameError)}
                                disabled={saving}
                            />
                            <Form.Control.Feedback type="invalid">{immediateNameError}</Form.Control.Feedback>
                        </Form.Group>
                        <Form.Group className="mb-3" controlId="location-map-url">
                            <Form.Label>Map URL <span className="text-body-secondary">(optional)</span></Form.Label>
                            <Form.Control
                                type="url"
                                value={mapURL}
                                onChange={(event) => setMapURL(event.target.value)}
                                disabled={saving}
                            />
                        </Form.Group>
                        <div className="d-flex gap-2">
                            <Button type="submit" disabled={saving || Boolean(name.trim() && immediateNameError)}>
                                {editingId ? "Save" : "Create"}
                            </Button>
                            {editingId && <Button type="button" variant="secondary" onClick={resetForm} disabled={saving}>Cancel</Button>}
                        </div>
                    </Form>
                </Card.Body>
            </Card>

            {loading ? <p role="status">Loading Locations...</p> : (
                <Table responsive hover>
                    <thead><tr><th>Name</th><th>Map URL</th><th><span className="visually-hidden">Actions</span></th></tr></thead>
                    <tbody>
                        {sortedLocations.map((location) => (
                            <tr key={location.id}>
                                <td>{location.name}</td>
                                <td>{location.map_url ? <a href={location.map_url} target="_blank" rel="noreferrer">Open map</a> : <span className="text-body-secondary">None</span>}</td>
                                <td className="text-end">
                                    <div className="d-flex justify-content-end gap-2">
                                        <Button size="sm" variant="outline-primary" onClick={() => beginEdit(location)} disabled={saving}>Edit</Button>
                                        <Button size="sm" variant="outline-danger" onClick={() => void tombstoneLocation(location)} disabled={saving}>Tombstone</Button>
                                    </div>
                                </td>
                            </tr>
                        ))}
                        {sortedLocations.length === 0 && <tr><td colSpan="3" className="text-body-secondary">No Locations.</td></tr>}
                    </tbody>
                </Table>
            )}
        </div>
    );
}
