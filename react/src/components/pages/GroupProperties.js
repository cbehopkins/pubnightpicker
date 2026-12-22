import { useEffect, useState } from "react";
import { Alert, Button, Card, Form } from "react-bootstrap";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { getUserFacingErrorMessage } from "../../permissions";

export default function GroupProperties() {
    const [groups, setGroups] = useState([]);
    const [groupId, setGroupId] = useState("");
    const [template, setTemplate] = useState("");
    const [savedTemplate, setSavedTemplate] = useState("");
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
                setTemplate(value);
                setSavedTemplate(value);
            } catch (loadError) {
                if (!active) return;
                setTemplate("");
                setSavedTemplate("");
                setError(getUserFacingErrorMessage(loadError, "Unable to load this Group's properties."));
            } finally {
                if (active) setLoading(false);
            }
        };
        void loadSettings();
        return () => { active = false; };
    }, [groupId]);

    const dirty = template !== savedTemplate;

    const discard = () => {
        if (dirty && !window.confirm("Discard unsaved changes?")) return;
        setTemplate(savedTemplate);
        setError("");
    };

    const save = async (event) => {
        event.preventDefault();
        if (!groupId) return;
        setSaving(true);
        setError("");
        try {
            const payload = await requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/settings`, {
                method: "PATCH",
                body: { meet_complete_template: template },
            });
            const value = typeof payload?.meet_complete_template === "string" ? payload.meet_complete_template : template;
            setTemplate(value);
            setSavedTemplate(value);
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
